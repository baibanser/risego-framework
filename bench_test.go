package rise_test

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/internal/radix"
)

// S3 的核心问题：控制器自动路由到底要不要用反射调用？
// 下面两组基准量化 reflect.Value.Call 的代价，作为 M0 决策依据。

func benchmarkHandler(*rise.Context) (any, error) { return "ok", nil }

type benchController struct{}

func (b *benchController) Read(c *rise.Context) (any, error) { return "ok", nil }

// 显式注册的 handler：编译期直接调用，零反射。
func BenchmarkDispatchDirect(b *testing.B) {
	h := rise.Handler(benchmarkHandler)
	ctx := rise.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_, _ = h(ctx)
	}
}

// 控制器自动路由：注册期定位方法，运行期仍需 reflect.Value.Call。
func BenchmarkDispatchReflect(b *testing.B) {
	m := reflect.ValueOf(&benchController{}).MethodByName("Read")
	ctx := rise.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	arg := []reflect.Value{reflect.ValueOf(ctx)}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = m.Call(arg)
	}
}

func BenchmarkMatchStatic(b *testing.B) {
	tree := radix.New()
	tree.Add(http.MethodGet, "/api/v1/user/list", benchmarkHandler)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_, _, _ = tree.Match(http.MethodGet, "/api/v1/user/list")
	}
}

func BenchmarkMatchParam(b *testing.B) {
	tree := radix.New()
	tree.Add(http.MethodGet, "/api/v1/user/:id/detail", benchmarkHandler)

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
