package db

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// ErrRecordNotFound 表示查询未命中记录。
var ErrRecordNotFound = errors.New("db: record not found")

func (q *Query) ctxOr() context.Context {
	if q.ctx != nil {
		return q.ctx
	}
	return context.Background()
}

// Rows 执行查询并返回结果集。
func (q *Query) Rows() (Rows, error) {
	if q.buildErr != nil {
		return nil, q.buildErr
	}
	if q.conn == nil {
		return nil, fmt.Errorf("db: connection is nil")
	}
	sql, args, err := q.buildSelect()
	if err != nil {
		return nil, err
	}
	return q.conn.Query(q.ctxOr(), sql, args...)
}

// Find 返回第一行（不存在返回 nil, nil）。
func (q *Query) Find() (map[string]any, error) {
	rows, err := q.Limit(1).Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	set, err := scanAll(rows)
	if err != nil {
		return nil, err
	}
	if len(set) == 0 {
		return nil, nil
	}
	return set[0], nil
}

// Value 返回第一行指定字段的值（对应 ThinkPHP 的 value()）。
func (q *Query) Value(field string) (any, error) {
	n := q
	if len(q.fields) == 0 {
		n = q.Field(field)
	}
	row, err := n.Limit(1).Find()
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrRecordNotFound
	}
	for _, v := range row {
		return v, nil
	}
	return nil, ErrRecordNotFound
}

// Select 返回全部行（对应 ThinkPHP 的 select()）。
func (q *Query) Select() ([]map[string]any, error) { return q.FindAll() }

// FindAll 返回全部行。
func (q *Query) FindAll() ([]map[string]any, error) {
	rows, err := q.Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAll(rows)
}

// Count 返回满足条件的行数。
func (q *Query) Count() (int64, error) {
	n := q.clone()
	n.fields = []string{`COUNT(*) AS "__count"`}
	n.orders = nil
	n.limit = 0
	n.offset = 0

	row, err := n.Find()
	if err != nil {
		return 0, err
	}
	if row == nil {
		return 0, nil
	}
	switch v := row["__count"].(type) {
	case int64:
		return v, nil
	case int:
		return int64(v), nil
	case float64:
		return int64(v), nil
	}
	return 0, nil
}

// Insert 插入一行，返回最后插入 ID（若无法获取则为 0）。
func (q *Query) Insert(data map[string]any) (int64, error) {
	return q.InsertGetID(data, "")
}

// InsertGetID 插入一行并返回自增主键。
//
// 方言决定取主键的方式：PostgreSQL 走 `RETURNING`，MySQL 走 LastInsertID。
func (q *Query) InsertGetID(data map[string]any, pk string) (int64, error) {
	if q.buildErr != nil {
		return 0, q.buildErr
	}
	if q.conn == nil {
		return 0, fmt.Errorf("db: connection is nil")
	}

	sql, args, useQuery, err := q.buildInsert(data, pk)
	if err != nil {
		return 0, err
	}

	if useQuery {
		rows, err := q.conn.Query(q.ctxOr(), sql, args...)
		if err != nil {
			return 0, err
		}
		defer rows.Close()
		if !rows.Next() {
			if err := rows.Err(); err != nil {
				return 0, err
			}
			return 0, ErrRecordNotFound
		}
		var id any
		if err := rows.Scan(&id); err != nil {
			return 0, err
		}
		return toInt64(id), nil
	}

	res, err := q.conn.Exec(q.ctxOr(), sql, args...)
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertID()
	return id, nil
}

// Update 按当前条件更新。
func (q *Query) Update(data map[string]any) (int64, error) {
	if q.buildErr != nil {
		return 0, q.buildErr
	}
	if len(data) == 0 {
		return 0, fmt.Errorf("db: update data is empty")
	}
	if q.conn == nil {
		return 0, fmt.Errorf("db: connection is nil")
	}

	g := q.grammar()
	keys := sortedKeys(data)

	var sb strings.Builder
	sb.WriteString("UPDATE ")
	sb.WriteString(g.QuoteIdent(q.table))
	sb.WriteString(" SET ")

	var args []any
	for i, k := range keys {
		if i > 0 {
			sb.WriteString(", ")
		}
		args = append(args, data[k])
		sb.WriteString(g.QuoteIdent(k))
		sb.WriteString(" = ")
		sb.WriteString(g.Placeholder(len(args)))
	}

	if len(q.wheres) > 0 {
		s, a := q.renderWheres(q.wheres, len(args))
		sb.WriteString(" WHERE ")
		sb.WriteString(s)
		args = append(args, a...)
	}

	res, err := q.conn.Exec(q.ctxOr(), sb.String(), args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected(), nil
}

// Delete 按当前条件删除。
func (q *Query) Delete() (int64, error) {
	if q.buildErr != nil {
		return 0, q.buildErr
	}
	if q.conn == nil {
		return 0, fmt.Errorf("db: connection is nil")
	}

	g := q.grammar()
	var sb strings.Builder
	sb.WriteString("DELETE FROM ")
	sb.WriteString(g.QuoteIdent(q.table))

	var args []any
	if len(q.wheres) > 0 {
		s, a := q.renderWheres(q.wheres, 0)
		sb.WriteString(" WHERE ")
		sb.WriteString(s)
		args = a
	}

	res, err := q.conn.Exec(q.ctxOr(), sb.String(), args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected(), nil
}

func (q *Query) buildInsert(data map[string]any, pk string) (sql string, args []any, useQuery bool, err error) {
	if q.table == "" {
		return "", nil, false, fmt.Errorf("db: table not set")
	}
	if len(data) == 0 {
		return "", nil, false, fmt.Errorf("db: insert data is empty")
	}

	g := q.grammar()
	keys := sortedKeys(data)

	var cols, marks []string
	for _, k := range keys {
		cols = append(cols, g.QuoteIdent(k))
		args = append(args, data[k])
		marks = append(marks, g.Placeholder(len(args)))
	}

	sql = fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)",
		g.QuoteIdent(q.table), strings.Join(cols, ", "), strings.Join(marks, ", "))

	suffix, useQuery := g.InsertReturning(pk)
	sql += suffix
	return sql, args, useQuery, nil
}

func scanAll(rows Rows) ([]map[string]any, error) {
	cols := rows.Columns()
	var out []map[string]any

	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		m := make(map[string]any, len(cols))
		for i, c := range cols {
			m[c] = vals[i]
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func toInt64(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case int32:
		return int64(n)
	case float64:
		return int64(n)
	case []byte:
		var out int64
		for _, b := range n {
			if b < '0' || b > '9' {
				break
			}
			out = out*10 + int64(b-'0')
		}
		return out
	}
	return 0
}
