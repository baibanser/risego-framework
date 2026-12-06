package instrument_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego-framework/db/instrument"
	"github.com/baibanser/risego-framework/log"
)

// newLogger 返回一个写入 buf 的 logger。
func newLogger(buf *bytes.Buffer) *log.Logger {
	return log.New(log.Options{Out: buf, Level: log.LevelDebug, JSON: false})
}

// 超过阈值应记 WARN，包含表名与耗时。
func TestSlowQueryLogged(t *testing.T) {
	var buf bytes.Buffer
	obs := instrument.New(instrument.Options{
		SlowThreshold: 10 * time.Millisecond,
		Logger:        newLogger(&buf),
	})

	obs.Observe(context.Background(), `SELECT * FROM users WHERE id = $1`, []any{1}, 30*time.Millisecond, nil)

	out := buf.String()
	if !strings.Contains(out, "slow sql") {
		t.Fatalf("应记录慢 SQL，实际: %q", out)
	}
	if !strings.Contains(out, "users") {
		t.Fatalf("应包含表名: %q", out)
	}
	if !strings.Contains(out, "kind=query") {
		t.Fatalf("应标明 query: %q", out)
	}
}

// 未超阈值不应记录。
func TestFastQueryNotLogged(t *testing.T) {
	var buf bytes.Buffer
	obs := instrument.New(instrument.Options{
		SlowThreshold: 100 * time.Millisecond,
		Logger:        newLogger(&buf),
	})

	obs.Observe(context.Background(), `SELECT * FROM users`, nil, time.Millisecond, nil)

	if buf.Len() != 0 {
		t.Fatalf("不应记录，实际: %q", buf.String())
	}
}

// SlowThreshold = 0 表示关闭慢查询检测。
func TestSlowDetectionDisabled(t *testing.T) {
	var buf bytes.Buffer
	obs := instrument.New(instrument.Options{
		SlowThreshold: 0,
		Logger:        newLogger(&buf),
	})

	obs.Observe(context.Background(), `SELECT * FROM users`, nil, 20*time.Millisecond, nil)

	if buf.Len() != 0 {
		t.Fatalf("关闭后不应记录，实际: %q", buf.String())
	}
}

// 错误必须记录，且优先于慢查询判断。
func TestErrorLogged(t *testing.T) {
	var buf bytes.Buffer
	obs := instrument.New(instrument.Options{
		SlowThreshold: time.Hour, // 慢查询几乎不会触发
		Logger:        newLogger(&buf),
	})

	obs.Observe(context.Background(), `SELECT * FROM orders`, nil, time.Millisecond, errors.New("boom"))

	out := buf.String()
	if !strings.Contains(out, "sql failed") {
		t.Fatalf("应记录失败，实际: %q", out)
	}
	if !strings.Contains(out, "boom") {
		t.Fatalf("应包含错误信息: %q", out)
	}
	if !strings.Contains(out, "orders") {
		t.Fatalf("应包含表名: %q", out)
	}
}

// 默认不记录 SQL 正文（避免把用户数据写进日志）。
func TestSQLNotLoggedByDefault(t *testing.T) {
	var buf bytes.Buffer
	obs := instrument.New(instrument.Options{
		SlowThreshold: time.Millisecond,
		Logger:        newLogger(&buf),
	})

	obs.Observe(context.Background(), `SELECT * FROM users WHERE phone = '13800138000'`, nil, 10*time.Millisecond, nil)

	out := buf.String()
	if strings.Contains(out, "13800138000") {
		t.Fatalf("默认不应记录 SQL 正文（隐私风险）: %q", out)
	}
	if !strings.Contains(out, "users") {
		t.Fatalf("表名应保留，便于定位: %q", out)
	}
}

// 显式打开 LogSQL 时才记录正文。
func TestSQLLoggedWhenEnabled(t *testing.T) {
	var buf bytes.Buffer
	obs := instrument.New(instrument.Options{
		SlowThreshold: time.Millisecond,
		Logger:        newLogger(&buf),
		LogSQL:        true,
	})

	obs.Observe(context.Background(), `SELECT * FROM users WHERE id = $1`, []any{7}, 10*time.Millisecond, nil)

	out := buf.String()
	if !strings.Contains(out, "SELECT * FROM users") {
		t.Fatalf("打开后应记录 SQL: %q", out)
	}
}

// 超长 SQL 要截断（批量 INSERT 可能有几十 KB）。
func TestSQLErrTruncated(t *testing.T) {
	var buf bytes.Buffer
	obs := instrument.New(instrument.Options{
		SlowThreshold: time.Millisecond,
		Logger:        newLogger(&buf),
		LogSQL:        true,
		MaxSQLLen:     50,
	})

	long := `INSERT INTO t (a) VALUES ` + strings.Repeat("(1),", 500)
	obs.Observe(context.Background(), long, nil, 10*time.Millisecond, nil)

	out := buf.String()
	if !strings.Contains(out, "truncated") {
		t.Fatalf("应标出截断: %q", out)
	}
	if len(out) > 2000 {
		t.Fatalf("日志过长（未截断）: %d 字节", len(out))
	}
}

// context 里的 trace_id 与 path 应带进日志。
func TestContextFields(t *testing.T) {
	var buf bytes.Buffer
	obs := instrument.New(instrument.Options{
		SlowThreshold: time.Millisecond,
		Logger:        newLogger(&buf),
	})

	ctx := instrument.WithTraceID(context.Background(), "trace-abc")
	ctx = instrument.WithPath(ctx, "/api/users")
	obs.Observe(ctx, `SELECT * FROM users`, nil, 10*time.Millisecond, nil)

	out := buf.String()
	if !strings.Contains(out, "trace-abc") {
		t.Fatalf("应包含 trace_id: %q", out)
	}
	if !strings.Contains(out, "/api/users") {
		t.Fatalf("应包含 path: %q", out)
	}
}

// Exec 路径也要监控。
func TestExecMonitored(t *testing.T) {
	var buf bytes.Buffer
	obs := instrument.New(instrument.Options{
		SlowThreshold: time.Millisecond,
		Logger:        newLogger(&buf),
	})

	obs.Observe(context.Background(), `UPDATE accounts SET balance = 0`, nil, 10*time.Millisecond, nil)

	out := buf.String()
	if !strings.Contains(out, "kind=exec") {
		t.Fatalf("应标明 exec: %q", out)
	}
	if !strings.Contains(out, "accounts") {
		t.Fatalf("应包含表名: %q", out)
	}
}

// 表名提取应覆盖四种语句与三种引号，取不到时返回空串而不是乱猜。
func TestTableExtraction(t *testing.T) {
	var buf bytes.Buffer
	obs := instrument.New(instrument.Options{
		SlowThreshold: time.Millisecond,
		Logger:        newLogger(&buf),
	})

	cases := map[string]string{
		`SELECT * FROM users`:                     "users",
		`select id from "order_item" where x = 1`: "order_item",
		"INSERT INTO logs (a) VALUES (1)":         "logs",
		`UPDATE stock SET n = 0`:                  "stock",
		`DELETE FROM sessions`:                    "sessions",
		`SELECT * FROM ` + "`mysql_tbl`":          "mysql_tbl",
		`SELECT 1`:                                "", // 无 FROM
	}
	for sql := range cases {
		buf.Reset()
		obs.Observe(context.Background(), sql, nil, 5*time.Millisecond, nil)
		out := buf.String()
		want := cases[sql]
		if want == "" {
			continue
		}
		if !strings.Contains(out, want) {
			t.Fatalf("SQL %q 应提取出表名 %q，日志: %q", sql, want, out)
		}
	}
}
