package instrument_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/db/instrument"
	"github.com/baibanser/risego-framework/internal/testdb"
	"github.com/baibanser/risego-framework/log"
)

// 真库验证：钩子确实被驱动的 Query/Exec 调用。
//
// 单元测试是直接调 Observe，这里验证的是「接线」——
// 钩子没接上时单测全绿，线上却一条日志都没有。
func TestObserverHookedIntoRealConn(t *testing.T) {
	conn := testdb.Open(t)

	var buf bytes.Buffer
	conn.SetObserver(instrument.New(instrument.Options{
		// 阈值设成 0 秒以上、但极短，保证任何查询都算慢
		SlowThreshold: time.Nanosecond,
		Logger:        log.New(log.Options{Out: &buf, Level: log.LevelDebug, JSON: false}),
	}).Observe)

	// 查询与写入各一次
	var one int
	rows, err := conn.Query(context.Background(), `SELECT 1 AS one`)
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	for rows.Next() {
		var v any
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		_ = v
	}
	rows.Close()
	_ = one

	// 用真正的写语句：kind 是按 SQL 首词推断的，
	// 用 Exec 跑 SELECT 会被正确识别成 query
	if _, err := conn.Exec(context.Background(), `CREATE TEMP TABLE obs_t (x INT)`); err != nil {
		t.Fatalf("exec 失败: %v", err)
	}

	out := buf.String()
	if n := strings.Count(out, "slow sql"); n < 2 {
		t.Fatalf("应至少记录 2 条慢 SQL，实际 %d 条：%q", n, out)
	}
	if !strings.Contains(out, "kind=query") {
		t.Fatalf("应有 query 类型: %q", out)
	}
	if !strings.Contains(out, "kind=exec") {
		t.Fatalf("应有 exec 类型: %q", out)
	}
}

// 钩子内部 panic 不能影响业务查询——这是最危险的失败模式。
func TestObserverPanicIsolated(t *testing.T) {
	conn := testdb.Open(t)

	conn.SetObserver(func(ctx context.Context, sql string, args []any, d time.Duration, err error) {
		panic("观测代码写错了")
	})

	// 查询仍应成功
	rows, err := conn.Query(context.Background(), `SELECT 1 AS v`)
	if err != nil {
		t.Fatalf("观测 panic 不应影响查询: %v", err)
	}
	rows.Close()

	if _, err := conn.Exec(context.Background(), `SELECT 1`); err != nil {
		t.Fatalf("观测 panic 不应影响写入: %v", err)
	}
}

// 未设置钩子时行为完全不变。
func TestNoObserverNoOverhead(t *testing.T) {
	conn := testdb.Open(t)

	if _, err := conn.Exec(context.Background(), `SELECT 1`); err != nil {
		t.Fatalf("无钩子时应正常: %v", err)
	}
}

var _ = db.Conn(nil)
