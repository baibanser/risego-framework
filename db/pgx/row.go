package pgx

import (
	"context"

	pgxlib "github.com/jackc/pgx/v5"

	"github.com/baibanser/risego-framework/db"
)

// Row 是单行结果，语义等价于 database/sql 的 *sql.Row。
//
// 存在的理由：db.Rows 的用法是 Next → Scan → Close 三步，
// 而 `SELECT count(*)` 和 `INSERT ... RETURNING id` 这类语句
// 每次都要写这三行，噪音远大于信息。QueryRow 把它们收成一行。
type Row struct {
	rows db.Rows
	err  error
}

// Scan 读取第一行。没有结果时返回 pgx.ErrNoRows（与 database/sql 的语义一致）。
func (r *Row) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	defer r.rows.Close()

	if !r.rows.Next() {
		if err := r.rows.Err(); err != nil {
			return err
		}
		return pgxlib.ErrNoRows
	}
	return r.rows.Scan(dest...)
}

// QueryRow 取单行结果。
//
//	var n int64
//	if err := conn.QueryRow(ctx, "SELECT count(*) FROM post").Scan(&n); err != nil {
//	    return err
//	}
//
// 注意：错误被推迟到 Scan 时才返回——这是 database/sql 的既有约定，
// 为的是让 `row := ...; row.Scan(&x)` 能写成一行。
func (c *Conn) QueryRow(ctx context.Context, sql string, args ...any) *Row {
	rows, err := c.Query(ctx, sql, args...)
	if err != nil {
		return &Row{err: err}
	}
	return &Row{rows: rows}
}

// QueryRow 在事务内取单行结果。
func (t *Tx) QueryRow(ctx context.Context, sql string, args ...any) *Row {
	rows, err := t.Query(ctx, sql, args...)
	if err != nil {
		return &Row{err: err}
	}
	return &Row{rows: rows}
}
