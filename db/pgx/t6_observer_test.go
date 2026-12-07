package pgx_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/baibanser/risego-framework/db/pgx"
	"github.com/baibanser/risego-framework/internal/testdb"
)

// T6-R1：事务内的 SQL 必须触发观测钩子。
// 此前 Tx.Query/Exec 不携带 observer——事务内（长事务持锁的重灾区）
// 对慢 SQL 告警与失败记录完全不可见。
func TestTxObserverFires(t *testing.T) {
	conn := testdb.Open(t)
	ctx := context.Background()

	var seen []string
	conn.SetObserver(func(_ context.Context, sql string, _ []any, _ time.Duration, _ error) {
		// Transaction 在测试 goroutine 上同步执行，无并发
		seen = append(seen, sql)
	})

	err := conn.Transaction(ctx, func(tx *pgx.Tx) error {
		_, err := tx.Exec(ctx, "SELECT 1")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(seen, "SELECT 1") {
		t.Fatalf("事务内 SQL 应触发观测钩子，实际观测到 %d 条", len(seen))
	}

	// 嵌套事务同样透传钩子
	seen = nil
	err = conn.Transaction(ctx, func(outer *pgx.Tx) error {
		return outer.Transaction(ctx, func(inner *pgx.Tx) error {
			_, err := inner.Exec(ctx, "SELECT 2")
			return err
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(seen, "SELECT 2") {
		t.Fatalf("嵌套事务内 SQL 应触发观测钩子，实际观测到 %d 条", len(seen))
	}
}
