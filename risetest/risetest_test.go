package risetest_test

import (
	"strings"
	"testing"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/risetest"
)

func TestIsolatedApp(t *testing.T) {
	a := risetest.New(t)
	a.Get("/ping", func(c *rise.Context) (any, error) { return "pong", nil })

	w := a.Client().Get("/ping")
	a.Client().AssertStatus(w, 200)
	if w.Body.String() != "pong" {
		t.Fatalf("body want pong got %q", w.Body.String())
	}
}

func TestJSONHelper(t *testing.T) {
	a := risetest.New(t)
	a.Get("/user/:id", func(c *rise.Context) (any, error) {
		return map[string]any{"id": c.Param("id"), "name": "张三"}, nil
	})

	var body struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	a.Client().JSON("/user/7", &body)

	if body.ID != "7" || body.Name != "张三" {
		t.Fatalf("解码不符: %+v", body)
	}
}

// 调试模式下：页面请求返回 HTML 调试页，AJAX 请求返回 JSON。
func TestErrorRendering(t *testing.T) {
	a := risetest.New(t)
	a.Get("/boom", func(c *rise.Context) (any, error) {
		return nil, rise.Abort(500, "kaboom")
	})

	page := a.Client().Get("/boom")
	a.Client().AssertStatus(page, 500)

	if ct := page.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("页面请求应返回 HTML，实际 %s", ct)
	}
	if !strings.Contains(page.Body.String(), "kaboom") {
		t.Fatal("调试页应包含错误信息")
	}
	if !strings.Contains(page.Body.String(), "Stack") {
		t.Fatal("调试页应包含堆栈")
	}

	ajax := a.Client().RequestWith("GET", "/boom", map[string]string{"X-Requested-With": "XMLHttpRequest"})
	a.Client().AssertStatus(ajax, 500)
	if ct := ajax.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("AJAX 应返回 JSON，实际 %s", ct)
	}
	if strings.Contains(ajax.Body.String(), "<html") {
		t.Fatal("AJAX 不应返回 HTML 页面")
	}
}

// 两个测试应用之间路由完全隔离。
func TestIsolationBetweenApps(t *testing.T) {
	a := risetest.New(t)
	a.Get("/only-a", func(c *rise.Context) (any, error) { return "a", nil })

	b := risetest.New(t)
	if w := b.Client().Get("/only-a"); w.Code != 404 {
		t.Fatalf("应用之间路由应隔离，实际 %d", w.Code)
	}
}

// 配置同样隔离。
func TestConfigIsolation(t *testing.T) {
	a := risetest.New(t)
	a.Config().Set("app.name", "app-a")

	b := risetest.New(t)
	if got := b.Config().String("app.name"); got != "" {
		t.Fatalf("配置应隔离，b 读到了 %q", got)
	}
}
