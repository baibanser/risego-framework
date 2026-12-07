package exception

// 调试错误页渲染器测试。
//
// 该包此前零测试（审查 T3-X1）：Render 的 JSON/HTML 分流、
// 调试页的 HTML 转义（XSS 面）、cleanStack 栈帧裁剪都是
// 用户可见行为，缺测试意味着重构无护栏。

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	rise "github.com/baibanser/risego-framework"
)

// 非 Debug 永远 JSON——即便浏览器请求。
func TestRenderJSONWhenNotDebug(t *testing.T) {
	r := &Renderer{Debug: false}
	c := newCtx(t, "Mozilla/5.0 (X11; Linux) Chrome", "application/html")
	r.Render(c, errors.New("boom"))

	body := c.Writer.(*httptest.ResponseRecorder).Body.String()
	if !strings.Contains(body, `"code"`) || strings.Contains(body, "<html") {
		t.Fatalf("非 Debug 应输出 JSON，实际 %q", body)
	}
}

// Debug + 浏览器请求 → HTML 调试页。
func TestRenderHTMLPageInDebug(t *testing.T) {
	r := &Renderer{Debug: true}
	c := newCtx(t, "Mozilla/5.0", "text/html")
	r.Render(c, rise.Abort(500, "db down"))

	w := c.Writer.(*httptest.ResponseRecorder)
	if w.Code != 500 {
		t.Fatalf("状态码应透传 500，实际 %d", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{"db down", "Request", "Stack", "<html"} {
		if !strings.Contains(body, want) {
			t.Fatalf("调试页缺 %q: %s", want, body)
		}
	}
}

// Debug + AJAX → JSON（不把 HTML 塞给 fetch 调用方）。
func TestRenderJSONForAjaxInDebug(t *testing.T) {
	r := &Renderer{Debug: true}
	c := newCtx(t, "Mozilla/5.0", "application/json")
	c.Request.Header.Set("X-Requested-With", "XMLHttpRequest")
	r.Render(c, errors.New("boom"))

	body := c.Writer.(*httptest.ResponseRecorder).Body.String()
	if strings.Contains(body, "<html") {
		t.Fatalf("AJAX 应拿 JSON，实际 %q", body)
	}
}

// 调试页转义：错误消息与请求头里的 HTML 不得透出。
func TestDebugPageEscapes(t *testing.T) {
	r := &Renderer{Debug: true}
	c := newCtx(t, `<script>alert(1)</script>`, "text/html")
	r.Render(c, errors.New(`<img src=x onerror=alert(2)>`))

	body := c.Writer.(*httptest.ResponseRecorder).Body.String()
	if strings.Contains(body, "<script>") || strings.Contains(body, "<img") {
		t.Fatalf("调试页未转义: %s", body)
	}
	if !strings.Contains(body, "&lt;img") {
		t.Fatal("错误消息应被转义后展示")
	}
}

// cleanStack 裁掉渲染器自身的栈帧，第一帧是业务代码。
func TestCleanStack(t *testing.T) {
	raw := []byte(`goroutine 1 [running]:
runtime/debug.Stack()
exception.Renderer.Render(...)
	exception/render.go:27
main.handler()
	main.go:10
main.main()
	main.go:5
`)
	got := cleanStack(raw)
	if strings.Contains(got, "Renderer.Render") || strings.Contains(got, "debug.Stack") {
		t.Fatalf("应裁掉渲染器帧: %s", got)
	}
	if !strings.HasPrefix(got, "main.handler") {
		t.Fatalf("第一帧应为业务代码: %q", got)
	}
}

// StatusOf 映射：普通 error → 500，Abort → 自带码。
func TestStatusMapping(t *testing.T) {
	if code, _ := rise.StatusOf(errors.New("x")); code != 500 {
		t.Fatalf("普通错误应映射 500，实际 %d", code)
	}
	if code, _ := rise.StatusOf(rise.Abort(404, "gone")); code != 404 {
		t.Fatalf("Abort 应保留状态码，实际 %d", code)
	}
}

func newCtx(t *testing.T, ua, accept string) *rise.Context {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/x?page=1", nil)
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", accept)
	return rise.NewContext(httptest.NewRecorder(), req)
}
