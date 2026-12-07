package pgx

import (
	"context"
	"errors"
	"time"

	pgxlib "github.com/jackc/pgx/v5"

	"github.com/baibanser/risego-framework/db"
)

// Tx 是事务句柄，同时实现 db.Conn——因此可以直接传给 orm.Of[T](tx)。
type Tx struct {
	tx pgxlib.Tx

	// observe 沿用来源连接的观测钩子（Conn.StartTrans/Transaction 注入）。
	// nil 表示不观测。事务内的 SQL 与池上执行同等观测——长事务持锁
	// 是慢 SQL 的重灾区，事务内漏观测等于监控盲区。
	observe func(ctx context.Context, sql string, args []any, d time.Duration, err error)
}

var _ db.Conn = (*Tx)(nil)

// Grammar 返回该驱动使用的方言（PostgreSQL）。
func (t *Tx) Grammar() db.Grammar { return db.DefaultGrammar }

// Query 在事务内查询。
func (t *Tx) Query(ctx context.Context, sql string, args ...any) (db.Rows, error) {
	start := time.Now()
	rows, err := t.tx.Query(ctx, sql, args...)
	if err != nil {
		err = wrapError(err)
		t.fireObserve(ctx, sql, args, time.Since(start), err)
		return nil, err
	}
	t.fireObserve(ctx, sql, args, time.Since(start), nil)
	return newRows(rows), nil
}

// Exec 在事务内写入。
func (t *Tx) Exec(ctx context.Context, sql string, args ...any) (db.Result, error) {
	start := time.Now()
	tag, err := t.tx.Exec(ctx, sql, args...)
	if err != nil {
		err = wrapError(err)
		t.fireObserve(ctx, sql, args, time.Since(start), err)
		return nil, err
	}
	t.fireObserve(ctx, sql, args, time.Since(start), nil)
	return result{tag: tag}, nil
}

// fireObserve 安全地调用观测钩子（与 Conn.fireObserve 同规则：panic 吞掉）。
func (t *Tx) fireObserve(ctx context.Context, sql string, args []any, d time.Duration, err error) {
	if t.observe == nil {
		return
	}
	defer func() { _ = recover() }()
	t.observe(ctx, sql, args, d, err)
}

// Commit 提交事务。
func (t *Tx) Commit(ctx context.Context) error {
	if err := t.tx.Commit(ctx); err != nil {
		return wrapError(err)
	}
	return nil
}

// Rollback 回滚事务（已提交时返回 nil，便于 defer 调用）。
func (t *Tx) Rollback(ctx context.Context) error {
	if err := t.tx.Rollback(ctx); err != nil {
		if errors.Is(err, pgxlib.ErrTxClosed) {
			return nil
		}
		return wrapError(err)
	}
	return nil
}

// Transaction 开启嵌套事务（PostgreSQL 的 SAVEPOINT）。
func (t *Tx) Transaction(ctx context.Context, fn func(tx *Tx) error) error {
	nested, err := t.tx.Begin(ctx)
	if err != nil {
		return wrapError(err)
	}

	committed := false
	defer func() {
		if !committed {
			_ = nested.Rollback(ctx)
		}
	}()

	if err := fn(&Tx{tx: nested, observe: t.observe}); err != nil {
		return err
	}
	if err := nested.Commit(ctx); err != nil {
		return wrapError(err)
	}
	committed = true
	return nil
}
