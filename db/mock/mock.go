// Package mock 是 M0 用的「录音式」数据库驱动。
//
// 它不真正执行 SQL，只记录并回放预设结果，用来验证：
//  1. 查询构造器生成的 SQL 是否符合预期（契约测试）
//  2. 扫描/解码逻辑是否正确
//
// 真实 PostgreSQL 集成测试在 M3 用 pgx 完成。
package mock

import (
	"context"
	"strings"
	"sync"

	"github.com/baibanser/risego-framework/db"
)

// Conn 是 db.Conn 的录音实现。
type Conn struct {
	mu sync.Mutex

	Queries [][2]any // [sql, args] 便于断言与打印

	// 回放数据：Query 时返回
	Columns []string
	Data    [][]any

	// Exec 时返回
	Affected int64
	InsertID int64

	FailWith error
}

var _ db.Conn = (*Conn)(nil)

func (c *Conn) record(sql string, args []any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Queries = append(c.Queries, [2]any{sql, args})
}

// Query 记录 SQL，并按预设返回结果集。
func (c *Conn) Query(_ context.Context, sql string, args ...any) (db.Rows, error) {
	c.record(sql, args)
	if c.FailWith != nil {
		return nil, c.FailWith
	}

	// INSERT ... RETURNING id：回放一行单列结果
	if i := strings.LastIndex(sql, "RETURNING "); i >= 0 {
		col := strings.Trim(sql[i+len("RETURNING "):], `" `)
		return &rows{cols: []string{col}, data: [][]any{{c.InsertID}}}, nil
	}

	if len(c.Data) == 0 {
		return &rows{cols: c.Columns}, nil
	}
	return &rows{cols: c.Columns, data: c.Data}, nil
}

// Exec 记录 SQL，返回预设的影响行数。
func (c *Conn) Exec(_ context.Context, sql string, args ...any) (db.Result, error) {
	c.record(sql, args)
	if c.FailWith != nil {
		return nil, c.FailWith
	}
	return result{affected: c.Affected, id: c.InsertID}, nil
}

// LastSQL 返回最近一次执行的 SQL。
func (c *Conn) LastSQL() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.Queries) == 0 {
		return ""
	}
	return c.Queries[len(c.Queries)-1][0].(string)
}

// LastArgs 返回最近一次执行的参数。
func (c *Conn) LastArgs() []any {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.Queries) == 0 {
		return nil
	}
	return c.Queries[len(c.Queries)-1][1].([]any)
}

// Reset 清空记录，便于复用。
func (c *Conn) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Queries = nil
}

type rows struct {
	cols []string
	data [][]any
	i    int
	err  error
}

func (r *rows) Columns() []string { return r.cols }

func (r *rows) Next() bool {
	if r.i >= len(r.data) {
		return false
	}
	r.i++
	return true
}

func (r *rows) Scan(dest ...any) error {
	if r.i == 0 || r.i > len(r.data) {
		return nil
	}
	row := r.data[r.i-1]
	for i := range dest {
		if i >= len(row) {
			break
		}
		if p, ok := dest[i].(*any); ok {
			*p = row[i]
		}
	}
	return nil
}

func (r *rows) Err() error   { return r.err }
func (r *rows) Close() error { return nil }

type result struct {
	affected int64
	id       int64
}

func (r result) RowsAffected() int64          { return r.affected }
func (r result) LastInsertID() (int64, error) { return r.id, nil }
