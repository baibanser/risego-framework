package rise_test

// Content-Type 优先级契约（审查 T2-R1a）：
// SetHeader 显式设置 > ContentType 字段 > 内容嗅探。

import (
	"net/http"
	"net/http/httptest"
	"testing"

	rise "github.com/baibanser/risego-framework"
)

// R1a 回归：SetHeader 显式设置的 Content-Type 不得被嗅探结果覆盖。
func TestExplicitContentTypeWins(t *testing.T) {
	app := rise.New()
	app.Get("/f", func(c *rise.Context) (any, error) {
		resp := rise.Text("hello")
		resp.SetHeader("Content-Type", "application/vnd.api+json")
		return resp, nil
	})
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/f", nil))
	if ct := w.Header().Get("Content-Type"); ct != "application/vnd.api+json" {
		t.Fatalf("显式 Content-Type 应保留，实际 %q", ct)
	}
}

// ContentType 字段优先于嗅探（既有语义锚定）。
func TestContentTypeFieldWinsOverSniff(t *testing.T) {
	app := rise.New()
	app.Get("/f", func(c *rise.Context) (any, error) {
		resp := rise.Text("hello")
		resp.ContentType = "application/custom"
		return resp, nil
	})
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/f", nil))
	if ct := w.Header().Get("Content-Type"); ct != "application/custom" {
		t.Fatalf("ContentType 字段应生效，实际 %q", ct)
	}
}

// 两者都没设时嗅探兜底（既有语义锚定）。
func TestContentTypeSniffed(t *testing.T) {
	app := rise.New()
	app.Get("/f", func(c *rise.Context) (any, error) {
		return rise.Text("hello"), nil
	})
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/f", nil))
	if ct := w.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Fatalf("嗅探应生效，实际 %q", ct)
	}
}
