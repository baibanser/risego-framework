// Package schemainspect 读取数据库表结构，供 db:inspect 生成模型。
//
// 只做读取与归一化，不做代码生成——生成逻辑在 internal/modelgen，
// 这样类型映射规则可以单独测试，不需要连数据库。
package schemainspect

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/baibanser/risego-framework/db/pgx"
)

// Column 是一列的结构信息。
type Column struct {
	Name     string
	UDT      string // PostgreSQL 内部类型名（int8 / varchar / jsonb / _text）
	Nullable bool
	HasDef   bool   // 是否有默认值
	Def      string // 默认值表达式（仅用于展示）
	Comment  string
	PK       bool
}

// Table 是一张表。
type Table struct {
	Name    string
	Comment string
	Columns []Column
}

// ForeignKey 是一条外键。
type ForeignKey struct {
	FromTable  string
	FromColumn string
	ToTable    string
	ToColumn   string
}

// Schema 是一份完整的库结构快照。
type Schema struct {
	Schema string
	Tables []Table
	FKs    []ForeignKey
}

// Table 按名查表。
func (s *Schema) Table(name string) (Table, bool) {
	for _, t := range s.Tables {
		if t.Name == name {
			return t, true
		}
	}
	return Table{}, false
}

// ForeignKeysOf 返回某张表的外键。
func (s *Schema) ForeignKeysOf(table string) []ForeignKey {
	var out []ForeignKey
	for _, fk := range s.FKs {
		if fk.FromTable == table {
			out = append(out, fk)
		}
	}
	return out
}

const qTables = `
SELECT c.relname,
       COALESCE(obj_description(c.oid, 'pg_class'), '')
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relkind = 'r'
ORDER BY c.relname`

// 注意：不要用 a.attrelid::regnamespace —— attrelid 是表 OID，
// regnamespace 是命名空间 OID，这个 cast 不存在（会静默返回 0 行）。
// 老老实实 JOIN pg_class 拿 relnamespace。
const qColumns = `
SELECT c.relname,
       a.attname,
       t.typname,
       NOT a.attnotnull                                    AS nullable,
       a.atthasdef                                         AS has_def,
       COALESCE(pg_get_expr(d.adbin, d.adrelid), '')       AS def,
       COALESCE(col_description(a.attrelid, a.attnum), '') AS comment
FROM pg_attribute a
JOIN pg_class c     ON c.oid = a.attrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
JOIN pg_type t      ON t.oid = a.atttypid
LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
WHERE n.nspname = $1
  AND c.relkind = 'r'
  AND a.attnum > 0
  AND NOT a.attisdropped
ORDER BY c.relname, a.attnum`

const qPrimaryKeys = `
SELECT c.relname, a.attname
FROM pg_constraint con
JOIN pg_class c ON c.oid = con.conrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
CROSS JOIN LATERAL unnest(con.conkey) AS k(attnum)
JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = k.attnum
WHERE con.contype = 'p' AND n.nspname = $1`

const qForeignKeys = `
SELECT c.relname      AS from_table,
       a.attname      AS from_column,
       rc.relname     AS to_table,
       ra.attname     AS to_column
FROM pg_constraint con
JOIN pg_class c  ON c.oid = con.conrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
JOIN pg_class rc ON rc.oid = con.confrelid
CROSS JOIN LATERAL unnest(con.conkey, con.confkey) AS k(fno, tno)
JOIN pg_attribute a  ON a.attrelid = con.conrelid  AND a.attnum = k.fno
JOIN pg_attribute ra ON ra.attrelid = con.confrelid AND ra.attnum = k.tno
WHERE con.contype = 'f' AND n.nspname = $1
ORDER BY c.relname, a.attnum`

// Inspect 读取指定 schema 的全部表结构。
func Inspect(ctx context.Context, conn *pgx.Conn, schema string) (*Schema, error) {
	if schema == "" {
		schema = "public"
	}

	out := &Schema{Schema: schema}

	// 表 + 注释
	rows, err := conn.Query(ctx, qTables, schema)
	if err != nil {
		return nil, fmt.Errorf("schemainspect: 读取表清单失败: %w", err)
	}
	defer rows.Close()

	index := map[string]int{}
	for rows.Next() {
		var name, comment string
		if err := rows.Scan(&name, &comment); err != nil {
			return nil, err
		}
		index[name] = len(out.Tables)
		out.Tables = append(out.Tables, Table{Name: name, Comment: comment})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	// 列
	rows, err = conn.Query(ctx, qColumns, schema)
	if err != nil {
		return nil, fmt.Errorf("schemainspect: 读取列失败: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var table string
		var col Column
		if err := rows.Scan(&table, &col.Name, &col.UDT, &col.Nullable, &col.HasDef, &col.Def, &col.Comment); err != nil {
			return nil, err
		}
		if i, ok := index[table]; ok {
			out.Tables[i].Columns = append(out.Tables[i].Columns, col)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	// 主键
	rows, err = conn.Query(ctx, qPrimaryKeys, schema)
	if err != nil {
		return nil, fmt.Errorf("schemainspect: 读取主键失败: %w", err)
	}
	defer rows.Close()

	pks := map[string]map[string]bool{}
	for rows.Next() {
		var table, col string
		if err := rows.Scan(&table, &col); err != nil {
			return nil, err
		}
		if pks[table] == nil {
			pks[table] = map[string]bool{}
		}
		pks[table][col] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	for i := range out.Tables {
		for j := range out.Tables[i].Columns {
			if pks[out.Tables[i].Name][out.Tables[i].Columns[j].Name] {
				out.Tables[i].Columns[j].PK = true
			}
		}
	}

	// 外键
	rows, err = conn.Query(ctx, qForeignKeys, schema)
	if err != nil {
		return nil, fmt.Errorf("schemainspect: 读取外键失败: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var fk ForeignKey
		if err := rows.Scan(&fk.FromTable, &fk.FromColumn, &fk.ToTable, &fk.ToColumn); err != nil {
			return nil, err
		}
		out.FKs = append(out.FKs, fk)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	sort.Slice(out.FKs, func(i, j int) bool {
		if out.FKs[i].FromTable != out.FKs[j].FromTable {
			return out.FKs[i].FromTable < out.FKs[j].FromTable
		}
		return out.FKs[i].FromColumn < out.FKs[j].FromColumn
	})
	return out, nil
}

// 忽略的系统表前缀。
var systemPrefixes = []string{"pg_", "sql_"}

// IsSystemTable 判断是否应跳过（系统表、迁移工具表）。
func IsSystemTable(name string) bool {
	for _, p := range systemPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}
