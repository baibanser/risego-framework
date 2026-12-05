package rise_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/internal/radix"
)

// 调度方式的成本对比。
//
// F3 决策为「显式注册 + 代码生成」，因此这里只保留两条零反射路径：
// 闭包与方法值。两者都应在 1ns 以内、0 分配。

func benchmarkClosure(*rise.Context) (any, error) { return "ok", nil }

type benchController struct{}

func (b *benchController) Read(c *rise.Context) (any, error) { return "ok", nil }

func BenchmarkDispatchClosure(b *testing.B) {
	h := rise.Handler(benchmarkClosure)
	ctx := rise.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_, _ = h(ctx)
	}
}

func BenchmarkDispatchMethodValue(b *testing.B) {
	ctl := &benchController{}
	h := rise.Handler(ctl.Read)
	ctx := rise.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_, _ = h(ctx)
	}
}

func BenchmarkMatchStatic(b *testing.B) {
	tree := radix.New()
	tree.Add(http.MethodGet, "/api/v1/user/list", benchmarkClosure)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_, _, _ = tree.Match(http.MethodGet, "/api/v1/user/list")
	}
}

func BenchmarkMatchParam(b *testing.B) {
	tree := radix.New()
	tree.Add(http.MethodGet, "/api/v1/user/:id/detail", benchmarkClosure)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_, _, _ = tree.Match(http.MethodGet, "/api/v1/user/42/detail")
	}
}

// 完整请求链路（含 Context 池、协商、写响应），衡量框架自身开销。
func BenchmarkServeHTTP(b *testing.B) {
	app := rise.New()
	app.Get("/api/v1/user/:id", func(c *rise.Context) (any, error) {
		return map[string]any{"id": c.Param("id")}, nil
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/user/42", nil)
	w := &discardWriter{header: http.Header{}}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		app.ServeHTTP(w, req)
	}
}

type discardWriter struct{ header http.Header }

func (d *discardWriter) Header() http.Header         { return d.header }
func (d *discardWriter) Write(b []byte) (int, error) { return len(b), nil }
func (d *discardWriter) WriteHeader(int)             {}
