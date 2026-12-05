package db

import "context"

// Conn 是数据库连接的最小抽象。
// M0 只定义形状并由 mock 实现；M3 由 pgx/v5 适配，database/sql 作为后备。
type Conn interface {
	Query(ctx context.Context, sql string, args ...any) (Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (Result, error)
}

// Rows 是查询结果集。
type Rows interface {
	Columns() []string
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close() error
}

// Result 是写操作结果。
type Result interface {
	RowsAffected() int64
	LastInsertID() (int64, error)
}
