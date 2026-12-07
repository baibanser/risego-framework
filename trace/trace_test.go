package trace_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/exception"
	"github.com/baibanser/risego-framework/risetest"
	"github.com/baibanser/risego-framework/trace"
)

// htmlHandler 返回一个完整 HTML 页面。
func htmlHandler(c *rise.Context) (any, error) {
	return rise.HTML(`<html><body><h1>hi</h1></body></html>`), nil
}

// 面板应注入到 </body> 之前。
func TestPanelInjected(t *testing.T) {
	app := risetest.New(t)
	app.Use(trace.Middleware(trace.Options{Enabled: true}))
	app.Get("/page", htmlHandler)

	body := app.Client().Get("/page").Body.String()

	if !strings.Contains(body, `id="rise-trace"`) {
		t.Fatalf("应注入面板，实际: %s", body)
	}
	// 面板必须在 </body> 之前
	panelIdx := strings.Index(body, `id="rise-trace"`)
	bodyEnd := strings.Index(body, "</body>")
	if panelIdx > bodyEnd {
		t.Fatalf("面板应在 </body> 之前")
	}
	// 原内容不能丢
	if !strings.Contains(body, "<h1>hi</h1>") {
		t.Fatalf("原内容被破坏: %s", body)
	}
}

// 禁用时不注入。
func TestPanelDisabled(t *testing.T) {
	app := risetest.New(t)
	app.Use(trace.Middleware(trace.Options{Enabled: false}))
	app.Get("/page", htmlHandler)

	body := app.Client().Get("/page").Body.String()
	if strings.Contains(body, "rise-trace") {
		t.Fatalf("禁用后不应注入: %s", body)
	}
	if !strings.Contains(body, "<h1>hi</h1>") {
		t.Fatalf("原内容应完整: %s", body)
	}
}

// JSON 响应绝不能被塞 HTML（会直接破坏响应）。
func TestJSONNotTouched(t *testing.T) {
	app := risetest.New(t)
	app.Use(trace.Middleware(trace.Options{Enabled: true}))
	app.Get("/api", func(c *rise.Context) (any, error) {
		return c.JSON(map[string]any{"ok": true}), nil
	})

	resp := app.Client().Get("/api")
	body := resp.Body.String()

	if strings.Contains(body, "rise-trace") {
		t.Fatalf("JSON 不应被注入: %s", body)
	}
	if !strings.Contains(body, `"ok":true`) {
		t.Fatalf("JSON 内容被破坏: %s", body)
	}
}

// 纯文本响应也不注入。
func TestTextNotTouched(t *testing.T) {
	app := risetest.New(t)
	app.Use(trace.Middleware(trace.Options{Enabled: true}))
	app.Get("/txt", func(c *rise.Context) (any, error) {
		return c.Text("plain text"), nil
	})

	body := app.Client().Get("/txt").Body.String()
	if strings.Contains(body, "rise-trace") {
		t.Fatalf("纯文本不应被注入: %s", body)
	}
	if body != "plain text" {
		t.Fatalf("内容被破坏: %q", body)
	}
}

// SQL 钩子应把查询记进当前请求的面板。
func TestSQLRecorded(t *testing.T) {
	app := risetest.New(t)
	app.Use(trace.Middleware(trace.Options{Enabled: true, LogSQL: true}))

	var collector *trace.Collector
	app.Get("/with-sql", func(c *rise.Context) (any, error) {
		collector = trace.From(c)
		if collector == nil {
			t.Fatal("应能取到 Collector")
		}
		// 模拟驱动回调
		trace.DBObserver()(c.Request.Context(), `SELECT * FROM users WHERE id = 1`, nil,
			30*time.Millisecond, nil)
		return rise.HTML(`<html><body>ok</body></html>`), nil
	})

	body := app.Client().Get("/with-sql").Body.String()

	if collector == nil {
		t.Fatal("Collector 未创建")
	}
	if len(collector.Queries()) != 1 {
		t.Fatalf("应记录 1 条 SQL，实际 %d", len(collector.Queries()))
	}
	if !strings.Contains(body, "users") {
		t.Fatalf("面板应显示 SQL，实际: %s", body)
	}
}

// 面板里 SQL 按耗时降序，慢的排前面。
func TestSlowSQLFirst(t *testing.T) {
	app := risetest.New(t)
	app.Use(trace.Middleware(trace.Options{Enabled: true, LogSQL: true}))

	app.Get("/many", func(c *rise.Context) (any, error) {
		obs := trace.DBObserver()
		ctx := c.Request.Context()
		obs(ctx, "SELECT * FROM fast_table", nil, time.Millisecond, nil)
		obs(ctx, "SELECT * FROM slow_table", nil, 200*time.Millisecond, nil)
		obs(ctx, "SELECT * FROM mid_table", nil, 50*time.Millisecond, nil)
		return rise.HTML(`<html><body>x</body></html>`), nil
	})

	body := app.Client().Get("/many").Body.String()

	slowIdx := strings.Index(body, "slow_table")
	midIdx := strings.Index(body, "mid_table")
	fastIdx := strings.Index(body, "fast_table")

	if slowIdx < 0 || midIdx < 0 || fastIdx < 0 {
		t.Fatalf("三条 SQL 都应显示: %s", body)
	}
	if !(slowIdx < midIdx && midIdx < fastIdx) {
		t.Fatalf("应按耗时降序排列: slow=%d mid=%d fast=%d", slowIdx, midIdx, fastIdx)
	}
}

// LogSQL=false 时只显示表名，不泄漏完整 SQL。
func TestSQLHiddenWhenDisabled(t *testing.T) {
	app := risetest.New(t)
	app.Use(trace.Middleware(trace.Options{Enabled: true, LogSQL: false}))

	app.Get("/hidden", func(c *rise.Context) (any, error) {
		trace.DBObserver()(c.Request.Context(),
			`SELECT phone FROM users WHERE phone = '13800138000'`, nil, time.Millisecond, nil)
		return rise.HTML(`<html><body>y</body></html>`), nil
	})

	body := app.Client().Get("/hidden").Body.String()

	if strings.Contains(body, "13800138000") {
		t.Fatalf("不应显示 SQL 参数（隐私）: %s", body)
	}
	if !strings.Contains(body, "users") {
		t.Fatalf("应至少显示表名: %s", body)
	}
}

// MaxSQLEntries 限制条数。
func TestMaxSQLEntries(t *testing.T) {
	app := risetest.New(t)
	app.Use(trace.Middleware(trace.Options{Enabled: true, MaxSQLEntries: 3}))

	var n int
	app.Get("/limit", func(c *rise.Context) (any, error) {
		obs := trace.DBObserver()
		for i := 0; i < 10; i++ {
			obs(c.Request.Context(), "SELECT 1", nil, time.Millisecond, nil)
		}
		n = len(trace.From(c).Queries())
		return rise.HTML(`<html><body>z</body></html>`), nil
	})

	app.Client().Get("/limit")
	if n != 3 {
		t.Fatalf("应只保留 3 条，实际 %d", n)
	}
}

// 响应里没有 </body> 时追加到末尾。
func TestNoBodyTagAppends(t *testing.T) {
	app := risetest.New(t)
	app.Use(trace.Middleware(trace.Options{Enabled: true}))
	app.Get("/frag", func(c *rise.Context) (any, error) {
		return rise.HTML(`<html><div>fragment</div></html>`), nil
	})

	body := app.Client().Get("/frag").Body.String()
	if !strings.Contains(body, "rise-trace") {
		t.Fatalf("应追加面板: %s", body)
	}
}

// 响应头 Content-Type 为 text/html 且无 <html> 标签时不应注入（多半是片段）。
func TestNonDocumentNotInjected(t *testing.T) {
	app := risetest.New(t)
	app.Use(trace.Middleware(trace.Options{Enabled: true}))
	app.Get("/piece", func(c *rise.Context) (any, error) {
		return rise.HTML(`<div>just a piece</div>`), nil
	})

	body := app.Client().Get("/piece").Body.String()
	if strings.Contains(body, "rise-trace") {
		t.Fatalf("非完整文档不应注入: %s", body)
	}
}

// handler 报错时也要把面板写出去，且不吞掉错误。
func TestPanelWithError(t *testing.T) {
	app := risetest.New(t)
	app.Use(trace.Middleware(trace.Options{Enabled: true}))
	app.Get("/boom", func(c *rise.Context) (any, error) {
		return nil, rise.Abort(500, "boom")
	})

	resp := app.Client().Get("/boom")
	if resp.Code != 500 {
		t.Fatalf("状态码应保持 500，实际 %d", resp.Code)
	}
}

// Chain 组合多个钩子。
func TestChain(t *testing.T) {
	var calls []string
	obs := trace.Chain(
		func(ctx context.Context, sql string, args []any, d time.Duration, err error) {
			calls = append(calls, "a")
		},
		nil,
		func(ctx context.Context, sql string, args []any, d time.Duration, err error) {
			calls = append(calls, "b")
		},
	)

	obs(context.Background(), "SELECT 1", nil, 0, nil)
	if len(calls) != 2 || calls[0] != "a" || calls[1] != "b" {
		t.Fatalf("Chain 顺序错误: %v", calls)
	}
}

// 状态码与总耗时出现在面板上。
func TestStatusAndTimingInPanel(t *testing.T) {
	app := risetest.New(t)
	app.Use(trace.Middleware(trace.Options{Enabled: true}))
	app.Get("/status", func(c *rise.Context) (any, error) {
		return rise.HTML(`<html><body>s</body></html>`), nil
	})

	body := app.Client().Get("/status").Body.String()
	if !strings.Contains(body, "200") {
		t.Fatalf("应显示状态码: %s", body)
	}
	if !strings.Contains(body, "/status") {
		t.Fatalf("应显示请求路径: %s", body)
	}
}

// ── T3 回归（审查 T-a/T-c）───────────────────────────────────────────

// T-a 回归：下游 panic 时 flusher 注册（defer）仍要发生，
// 缓冲的 HTML 500 页必须写出去，不得静默丢失。
func TestPanicStillFlushesBufferedPage(t *testing.T) {
	app := rise.New()
	app.SetDebug(true)
	app.SetErrorRenderer(&exception.Renderer{Debug: true})
	app.Use(trace.Middleware(trace.Options{Enabled: true}))
	app.Get("/boom", func(c *rise.Context) (any, error) {
		panic("boom")
	})

	srv := httptest.NewServer(app)
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/boom")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != 500 {
		t.Fatalf("panic 后应返回 500，实际 %d（缓冲页丢失）", resp.StatusCode)
	}
	if !strings.Contains(string(body), "boom") {
		t.Fatalf("错误页应包含错误信息: %q", body[:min(200, len(body))])
	}
}

// T-c 回归：大 HTML（>2MB）中途转 passthrough 时已缓冲的
// WriteHeader 必须透传，否则隐式 200 吞掉显式状态码。
func TestLargeHTMLKeepsStatus(t *testing.T) {
	app := rise.New()
	app.Use(trace.Middleware(trace.Options{Enabled: true}))
	app.Get("/big", func(c *rise.Context) (any, error) {
		resp := rise.HTML(strings.Repeat("<html>x", 500*1024))
		resp.SetStatus(201)
		return resp, nil
	})

	srv := httptest.NewServer(app)
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/big")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)

	if resp.StatusCode != 201 {
		t.Fatalf("大响应应保留 201，实际 %d", resp.StatusCode)
	}
}
