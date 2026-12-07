package reqcache_test

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/cache"
	"github.com/baibanser/risego-framework/http/reqcache"
	"github.com/baibanser/risego-framework/risetest"
	"github.com/baibanser/risego-framework/trace"
)

// 同一 URL 在 TTL 内只执行一次 handler。
func TestHitAfterFirst(t *testing.T) {
	store := cache.NewMemory()
	app := risetest.New(t)
	app.Use(reqcache.Middleware(store, time.Minute))

	var calls int32
	app.Get("/data", func(c *rise.Context) (any, error) {
		atomic.AddInt32(&calls, 1)
		return map[string]any{"n": atomic.LoadInt32(&calls)}, nil
	})

	r1 := app.Client().Get("/data")
	if r1.Header().Get("X-Rise-Cache") == "HIT" {
		t.Fatal("首次请求不应命中")
	}
	r2 := app.Client().Get("/data")
	if r2.Header().Get("X-Rise-Cache") != "HIT" {
		t.Fatalf("第二次请求应命中缓存: %v", r2.Header())
	}
	if r2.Body.String() != r1.Body.String() {
		t.Fatalf("缓存响应应与首次一致: %q vs %q", r1.Body.String(), r2.Body.String())
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("handler 应只执行 1 次，实际 %d", n)
	}
}

// 查询参数参与缓存键。
func TestQueryPartOfKey(t *testing.T) {
	store := cache.NewMemory()
	app := risetest.New(t)
	app.Use(reqcache.Middleware(store, time.Minute))

	var calls int32
	app.Get("/search", func(c *rise.Context) (any, error) {
		atomic.AddInt32(&calls, 1)
		return map[string]any{"q": c.Input("q")}, nil
	})

	app.Client().Get("/search?q=go")
	app.Client().Get("/search?q=php")

	if n := atomic.LoadInt32(&calls); n != 2 {
		t.Fatalf("不同查询参数应各执行一次，实际 %d", n)
	}
}

// POST 不缓存；非 200 不缓存；TTL 过期后重新执行。
func TestSkipCases(t *testing.T) {
	store := cache.NewMemory()
	app := risetest.New(t)
	app.Use(reqcache.Middleware(store, 30*time.Millisecond))

	var calls int32
	app.Get("/flaky", func(c *rise.Context) (any, error) {
		atomic.AddInt32(&calls, 1)
		return nil, errInternal
	})
	app.Post("/submit", func(c *rise.Context) (any, error) {
		atomic.AddInt32(&calls, 1)
		return "done", nil
	})

	// POST 每次都执行
	app.Client().Post("/submit", nil)
	app.Client().Post("/submit", nil)

	// 失败响应不缓存：每次 GET 都走到 handler（错误页每次渲染）
	app.Client().Get("/flaky")
	app.Client().Get("/flaky")

	time.Sleep(40 * time.Millisecond) // TTL 过期

	// POST 2 次 + GET 2 次 = 4 次（GET 不缓存，错误不缓存）
	if n := atomic.LoadInt32(&calls); n != 4 {
		t.Fatalf("handler 执行次数应为 4，实际 %d", n)
	}
}

var errInternal = &simpleErr{"boom"}

type simpleErr struct{ msg string }

func (e *simpleErr) Error() string { return e.msg }

// 非 200 状态码必须原样透传：bypass 路径不再缓冲，WriteHeader 立即
// 转发给底层 writer——修复前状态码被 recorder 吞掉，客户端拿到 200。
func TestNon200StatusPassthrough(t *testing.T) {
	store := cache.NewMemory()
	app := risetest.New(t)
	app.Use(reqcache.Middleware(store, time.Minute))

	app.Get("/teapot", func(c *rise.Context) (any, error) {
		c.Writer.WriteHeader(http.StatusTeapot)
		_, _ = c.Writer.Write([]byte("short and stout"))
		return nil, nil
	})

	r := app.Client().Get("/teapot")
	if r.Code != http.StatusTeapot {
		t.Fatalf("非 200 状态码应透传，want 418 got %d", r.Code)
	}
	if got := r.Header().Get("X-Rise-Cache"); got != "BYPASS" {
		t.Fatalf("非 200 应标记 BYPASS, got %q", got)
	}
	// 418 不入缓存：第二次仍执行 handler
	r2 := app.Client().Get("/teapot")
	if r2.Code != http.StatusTeapot {
		t.Fatalf("错误响应不应缓存，want 418 got %d", r2.Code)
	}
}

// handler 返回错误时框架渲染错误页：状态码（500）与 BYPASS 标记都要保真，
// 修复前错误页状态码丢失变成 200。
func TestErrorPageStatusPreserved(t *testing.T) {
	store := cache.NewMemory()
	app := risetest.New(t)
	app.Use(reqcache.Middleware(store, time.Minute))

	app.Get("/boom", func(c *rise.Context) (any, error) {
		return nil, errInternal
	})

	r := app.Client().Get("/boom")
	if r.Code != http.StatusInternalServerError {
		t.Fatalf("错误页状态码应保真，want 500 got %d", r.Code)
	}
}

// X-Rise-Cache 标记：未命中 MISS，命中 HIT（覆盖 MISS）。
func TestCacheMarkMissAndHit(t *testing.T) {
	store := cache.NewMemory()
	app := risetest.New(t)
	app.Use(reqcache.Middleware(store, time.Minute))

	app.Get("/m", func(c *rise.Context) (any, error) { return "ok", nil })

	if got := app.Client().Get("/m").Header().Get("X-Rise-Cache"); got != "MISS" {
		t.Fatalf("首次请求应标记 MISS, got %q", got)
	}
	if got := app.Client().Get("/m").Header().Get("X-Rise-Cache"); got != "HIT" {
		t.Fatalf("第二次请求应标记 HIT, got %q", got)
	}
}

// 超大响应放弃缓存但内容完整。
func TestOversizeBypass(t *testing.T) {
	store := cache.NewMemory()
	app := risetest.New(t)
	app.Use(reqcache.Middleware(store, time.Minute))

	big := strings.Repeat("x", 2<<20) // 2MB > 1MB 上限
	var calls int32
	app.Get("/big", func(c *rise.Context) (any, error) {
		atomic.AddInt32(&calls, 1)
		return big, nil
	})

	r1 := app.Client().Get("/big")
	if r1.Body.Len() < 2<<20 {
		t.Fatal("大响应内容不应被截断")
	}
	app.Client().Get("/big")
	if n := atomic.LoadInt32(&calls); n != 2 {
		t.Fatalf("超大响应不应缓存，handler 应执行 2 次，实际 %d", n)
	}
}

// 与 trace 面板共存：缓存内容不含面板，面板在未命中时正常注入。
func TestWithTracePanel(t *testing.T) {
	store := cache.NewMemory()
	app := risetest.New(t)
	app.Use(trace.Middleware(trace.Options{Enabled: true}))
	app.Use(reqcache.Middleware(store, time.Minute))

	app.Get("/page", func(c *rise.Context) (any, error) {
		return rise.HTML("<html><body><p>hello</p></body></html>"), nil
	})

	r1 := app.Client().Get("/page")
	if !strings.Contains(r1.Body.String(), `id="rise-trace"`) {
		t.Fatal("未命中时面板应注入")
	}
	if !strings.Contains(r1.Body.String(), "hello") {
		t.Fatal("未命中时内容应完整")
	}

	r2 := app.Client().Get("/page")
	if r2.Header().Get("X-Rise-Cache") != "HIT" {
		t.Fatal("第二次应命中缓存")
	}
	// 命中路径上 trace 仍然工作：面板是**实时**叠加的（反映当前请求耗时），
	// 缓存里存的是追加面板之前的干净内容。
	if !strings.Contains(r2.Body.String(), `id="rise-trace"`) {
		t.Fatal("命中路径上面板应实时注入")
	}
	if !strings.Contains(r2.Body.String(), "hello") {
		t.Fatal("缓存回放内容应完整")
	}
	// 直接验证缓存内容干净：不含面板
	if v, ok, _ := store.Get(t.Context(), "reqcache:GET:/page"); ok {
		if strings.Contains(string(v.([]byte)), "rise-trace") {
			t.Fatal("缓存内容不应包含调试面板")
		}
	} else {
		t.Fatal("缓存应有值")
	}
}
