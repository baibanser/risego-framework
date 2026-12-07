package db

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
	} else if !slices.Contains(n.fields, field) {
		// 调用方指名要 field，而已设字段集合里没有它：以指名字段为准。
		// 此前返回第一列的值，与期望不符时毫无提示。
		n = n.clone()
		n.fields = []string{field}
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
func (q *Query) Select() ([]map[string]any, error) {
	rows, err := q.Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAll(rows)
}

// Count 返回满足条件的行数。
func (q *Query) Count() (int64, error) {
	v, err := q.aggregate("COUNT(*)", "")
	if err != nil {
		return 0, err
	}
	return toInt64(v), nil
}

// Sum 返回指定字段的和（对应 ThinkPHP 的 sum）。
func (q *Query) Sum(field string) (float64, error) {
	v, err := q.aggregate("SUM("+q.grammar().QuoteIdent(field)+")", "")
	return toFloat64(v), err
}

// Min 返回指定字段的最小值。
func (q *Query) Min(field string) (any, error) {
	return q.aggregate("MIN("+q.grammar().QuoteIdent(field)+")", "")
}

// Max 返回指定字段的最大值。
func (q *Query) Max(field string) (any, error) {
	return q.aggregate("MAX("+q.grammar().QuoteIdent(field)+")", "")
}

// Avg 返回指定字段的平均值。
func (q *Query) Avg(field string) (float64, error) {
	v, err := q.aggregate("AVG("+q.grammar().QuoteIdent(field)+")", "")
	return toFloat64(v), err
}

// aggregate 执行聚合函数。聚合不受排序与分页影响。
func (q *Query) aggregate(expr, _ string) (any, error) {
	if q.buildErr != nil {
		return nil, q.buildErr
	}
	n := q.clone()
	n.fields = []string{expr + ` AS "__agg"`}
	n.orders = nil
	n.limit = 0
	n.offset = 0
	// 聚合本身就是一个整体，GROUP BY 会让它变成多行——这里清掉，
	// 需要「每组计数」应显式 Group + Field + Select，而不是期望 Count 返回多值。
	n.groups = nil
	n.havings = nil

	row, err := n.Find()
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, nil
	}
	return row["__agg"], nil
}

// Column 返回某一列的值切片；指定 key 时返回 map[key]value（对应 ThinkPHP 的 column）。
func (q *Query) Column(field string, key ...string) (any, error) {
	n := q
	if len(key) > 0 && key[0] != "" {
		n = q.Field(key[0], field)
	} else {
		n = q.Field(field)
	}

	rows, err := n.Select()
	if err != nil {
		return nil, err
	}

	if len(key) > 0 && key[0] != "" {
		out := make(map[string]any, len(rows))
		for _, r := range rows {
			out[fmt.Sprint(r[key[0]])] = r[field]
		}
		return out, nil
	}

	out := make([]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, r[field])
	}
	return out, nil
}

// Chunk 分块处理结果（对应 ThinkPHP 的 chunk）。
//
// 回调返回 false 时提前终止。返回 true 表示全部处理完毕。
//
// 注意：OFFSET 翻页的页界依赖确定的行序——没有排序时 PG 不保证
// 每页顺序一致，迭代期间有写入会跳行或重复。要稳定的分块请用
// ChunkByID（keyset 翻页），或在查询上先 Order 一个唯一列。
func (q *Query) Chunk(size int, fn func(rows []map[string]any) bool) error {
	if size <= 0 {
		return fmt.Errorf("db: chunk size must be positive")
	}

	page := 1
	for {
		rows, err := q.clone().Page(page, size).Select()
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		if !fn(rows) {
			return nil
		}
		if len(rows) < size {
			return nil
		}
		page++
	}
}

// ChunkByID 按单调主键游标分块处理（keyset 翻页）。
//
//	Where pk > lastID ORDER BY pk LIMIT size
//
// 与 Chunk（OFFSET 翻页）的两点差异：
//  1. 大表不退化——OFFSET 是 O(page·n) 扫描，keyset 每页都是索引直达；
//  2. 迭代期间其他事务插入/删除不会跳行或重复处理。
//
// 要求表有单调递增的 pk 列（默认 "id"）。回调返回 false 提前终止。
func (q *Query) ChunkByID(size int, fn func(rows []map[string]any) bool) error {
	return q.ChunkByIDField("id", size, fn)
}

// ChunkByIDField 同 ChunkByID，但允许指定主键列名。
func (q *Query) ChunkByIDField(pk string, size int, fn func(rows []map[string]any) bool) error {
	if size <= 0 {
		return fmt.Errorf("db: chunk size must be positive")
	}
	if pk == "" {
		return fmt.Errorf("db: chunkByIDField 主键列不能为空")
	}

	var lastID any
	first := true
	for {
		n := q.clone()
		// 覆盖调用方的排序与分页——keyset 翻页的语义由本方法全权负责
		n.orders = nil
		n.limit = 0
		n.offset = 0
		if !first {
			n = n.Where(pk, ">", lastID)
		}
		rows, err := n.Order(pk).Limit(size).Select()
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		last, ok := rows[len(rows)-1][pk]
		if !ok {
			return fmt.Errorf("db: chunkByIDField 结果行缺少主键列 %q", pk)
		}
		if !fn(rows) {
			return nil
		}
		if len(rows) < size {
			return nil
		}
		lastID = last
		first = false
	}
}

// SetInc 把字段原子自增（对应 ThinkPHP 的 setInc）。
func (q *Query) SetInc(field string, step ...any) (int64, error) {
	return q.incDec(field, "+", step)
}

// SetDec 把字段原子自减（对应 ThinkPHP 的 setDec）。
func (q *Query) SetDec(field string, step ...any) (int64, error) {
	return q.incDec(field, "-", step)
}

func (q *Query) incDec(field, op string, step []any) (int64, error) {
	if q.buildErr != nil {
		return 0, q.buildErr
	}
	if q.table == "" {
		return 0, fmt.Errorf("db: table not set")
	}
	if q.conn == nil {
		return 0, fmt.Errorf("db: connection is nil")
	}

	g := q.grammar()
	delta := any(1)
	if len(step) > 0 {
		delta = step[0]
	}

	var sb strings.Builder
	sb.WriteString("UPDATE ")
	sb.WriteString(g.QuoteIdent(q.table))
	sb.WriteString(" SET ")
	sb.WriteString(g.QuoteIdent(field))
	sb.WriteString(" = ")
	sb.WriteString(g.QuoteIdent(field))
	sb.WriteString(" ")
	sb.WriteString(op)
	sb.WriteString(" ")
	sb.WriteString(g.Placeholder(1))

	args := []any{delta}
	if len(q.wheres) > 0 {
		s, a, _, err := q.renderWheres(q.wheres, 1)
		if err != nil {
			return 0, err
		}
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

// InsertAll 批量插入，返回首个自增 ID（对应 ThinkPHP 的 insertAll）。
func (q *Query) InsertAll(rows []map[string]any) (int64, error) {
	if q.buildErr != nil {
		return 0, q.buildErr
	}
	if q.table == "" {
		return 0, fmt.Errorf("db: table not set")
	}
	if len(rows) == 0 {
		return 0, fmt.Errorf("db: insertAll data is empty")
	}
	if q.conn == nil {
		return 0, fmt.Errorf("db: connection is nil")
	}

	g := q.grammar()
	cols := sortedKeys(rows[0])

	// 按绑定参数上限分块：PG 单语句绑定参数上限 65535，
	// 30 列 × 2000 行就爆（bind message has N parameters）。
	// 每块一条独立 INSERT；无事务时块间非原子。
	maxPerStmt := maxBindParams / len(cols)
	if maxPerStmt == 0 {
		return 0, fmt.Errorf("db: insertAll 列数 %d 超过单语句绑定参数上限 %d", len(cols), maxBindParams)
	}

	var totalID int64
	for start := 0; start < len(rows); start += maxPerStmt {
		end := start + maxPerStmt
		if end > len(rows) {
			end = len(rows)
		}
		id, err := q.insertRows(g, cols, rows[start:end])
		if err != nil {
			return 0, err
		}
		if id > totalID {
			totalID = id
		}
	}
	return totalID, nil
}

// maxBindParams 是 PostgreSQL 协议的单语句绑定参数上限。
const maxBindParams = 65535

// insertRows 渲染并执行一批行的 INSERT（InsertAll 的单块执行体）。
func (q *Query) insertRows(g Grammar, cols []string, rows []map[string]any) (int64, error) {
	var sb strings.Builder
	args := make([]any, 0, len(rows)*len(cols))

	sb.WriteString("INSERT INTO ")
	sb.WriteString(g.QuoteIdent(q.table))
	sb.WriteString(" (")
	for i, c := range cols {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(g.QuoteIdent(c))
	}
	sb.WriteString(") VALUES ")

	for r, row := range rows {
		if r > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString("(")
		for i, c := range cols {
			if i > 0 {
				sb.WriteString(", ")
			}
			args = append(args, row[c])
			sb.WriteString(g.Placeholder(len(args)))
		}
		sb.WriteString(")")
	}

	// 批量 upsert：ON CONFLICT 子句只写一次，作用于整条多行 INSERT
	if q.conflict != nil {
		clause, cerr := q.buildConflictClause(g, &args)
		if cerr != nil {
			return 0, cerr
		}
		sb.WriteString(clause)
	}

	res, err := q.conn.Exec(q.ctxOr(), sb.String(), args...)
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertID()
	return id, nil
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
			// ON CONFLICT DO NOTHING 命中冲突时，数据库不返回任何行。
			// 这不是错误——调用方用「返回 0」判断「已存在、没插入」。
			// 其余场景（普通 INSERT ... RETURNING 没返回行）才是异常。
			if q.conflict != nil {
				return 0, nil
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
	if q.table == "" {
		return 0, fmt.Errorf("db: table not set")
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
		s, a, _, err := q.renderWheres(q.wheres, len(args))
		if err != nil {
			return 0, err
		}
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
	if q.table == "" {
		return 0, fmt.Errorf("db: table not set")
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
		s, a, _, err := q.renderWheres(q.wheres, 0)
		if err != nil {
			return 0, err
		}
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

	// 冲突子句必须插在 RETURNING 之前：SQL 语法要求
	// `INSERT ... VALUES ... ON CONFLICT ... RETURNING ...`。
	// 顺序写反是个很隐蔽的错误——PG 会直接语法报错，但错误信息
	// 指向 RETURNING 附近，容易以为是那边的问题。
	if q.conflict != nil {
		clause, cerr := q.buildConflictClause(g, &args)
		if cerr != nil {
			return "", nil, false, cerr
		}
		sql += clause
	}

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

func toFloat64(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case float32:
		return float64(n)
	case int64:
		return float64(n)
	case int:
		return float64(n)
	case int32:
		return float64(n)
	}
	return 0
}
