package csrf_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/http/csrf"
	"github.com/baibanser/risego-framework/risetest"
	"github.com/baibanser/risego-framework/session"
)

// newApp 起一个挂了 csrf 中间件、带会话读写 handler 的测试应用。
func newApp(t *testing.T) *risetest.App {
	t.Helper()
	app := risetest.New(t)
	app.Use(csrf.Middleware())

	app.Get("/form", func(c *rise.Context) (any, error) {
		// Token() 幂等：同一会话两次取值必须一致
		t1 := csrf.Token(c)
		t2 := csrf.Token(c)
		if t1 != t2 {
			t.Errorf("Token() 两次取值不一致: %q / %q", t1, t2)
		}
		return t1, nil
	})
	app.Get("/rotate", func(c *rise.Context) (any, error) {
		return csrf.Refresh(c), nil
	})
	app.Post("/submit", func(c *rise.Context) (any, error) {
		return "ok", nil
	})
	return app
}

// browser 是最简单的「浏览器替身」：记住会话 Cookie 并在后续请求带上。
//
// risetest.Client 不维护 Cookie jar（现有会话测试都是直发请求），
// 而 CSRF 的核心恰恰是「同一会话内令牌稳定」，这里手工回放 Set-Cookie。
type browser struct {
	t   *testing.T
	app *risetest.App
	sid string
}

func newBrowser(t *testing.T, app *risetest.App) *browser {
	return &browser{t: t, app: app}
}

// do 发请求并更新会话 Cookie。
func (b *browser) do(method, path string, headers map[string]string, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if body != "" {
		req.Body = io.NopCloser(strings.NewReader(body))
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if b.sid != "" {
		req.AddCookie(&http.Cookie{Name: session.DefaultCookie, Value: b.sid})
	}
	w := httptest.NewRecorder()
	b.app.ServeHTTP(w, req)
	if ck := w.Header().Get("Set-Cookie"); ck != "" {
		b.sid = cookieValue(ck)
	}
	return w
}

func (b *browser) get(path string) *httptest.ResponseRecorder {
	return b.do(http.MethodGet, path, nil, "")
}

// cookieValue 从 Set-Cookie 头取值部分（首段；属性在分号后）。
func cookieValue(sc string) string {
	if i := strings.IndexByte(sc, ';'); i >= 0 {
		sc = sc[:i]
	}
	if i := strings.IndexByte(sc, '='); i >= 0 {
		return sc[i+1:]
	}
	return ""
}

// TestMiddlewareGETEnsuresToken GET 请求不验证，但要惰性生成令牌，
// 且令牌在同一会话内稳定（多标签页并存的保证）。
func TestMiddlewareGETEnsuresToken(t *testing.T) {
	app := newApp(t)
	b := newBrowser(t, app)

	r1 := b.get("/form")
	if r1.Code != http.StatusOK {
		t.Fatalf("GET 应 200: %d", r1.Code)
	}
	tok1 := strings.TrimSpace(r1.Body.String())
	if len(tok1) != 32 {
		t.Fatalf("令牌应为 32 字符，实际 %q", tok1)
	}

	r2 := b.get("/form")
	if strings.TrimSpace(r2.Body.String()) != tok1 {
		t.Fatal("同一会话内令牌应稳定")
	}
}

// TestMiddlewareBlocksMissingToken POST 不带令牌必须 403。
func TestMiddlewareBlocksMissingToken(t *testing.T) {
	app := newApp(t)
	b := newBrowser(t, app)
	b.get("/form")

	form := url.Values{"name": {"x"}}
	r := b.do(http.MethodPost, "/submit",
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
		form.Encode())
	if r.Code != http.StatusForbidden {
		t.Fatalf("缺令牌应 403，实际 %d", r.Code)
	}
	if !strings.Contains(r.Body.String(), "CSRF") {
		t.Fatalf("403 响应应说明原因: %s", r.Body.String())
	}
}

// TestMiddlewareBlocksWrongToken 令牌错误也必须 403。
func TestMiddlewareBlocksWrongToken(t *testing.T) {
	app := newApp(t)
	b := newBrowser(t, app)
	b.get("/form") // 让会话里生成令牌

	form := url.Values{csrf.FieldName: {"00000000000000000000000000000000"}}
	r := b.do(http.MethodPost, "/submit",
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
		form.Encode())
	if r.Code != http.StatusForbidden {
		t.Fatalf("错误令牌应 403，实际 %d", r.Code)
	}
}

// TestMiddlewareAcceptsFormToken 表单字段携带正确令牌应放行。
func TestMiddlewareAcceptsFormToken(t *testing.T) {
	app := newApp(t)
	b := newBrowser(t, app)
	tok := strings.TrimSpace(b.get("/form").Body.String())

	form := url.Values{csrf.FieldName: {tok}}
	r := b.do(http.MethodPost, "/submit",
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
		form.Encode())
	if r.Code != http.StatusOK {
		t.Fatalf("正确令牌应 200，实际 %d: %s", r.Code, r.Body.String())
	}
}

// TestMiddlewareAcceptsHeaderToken Ajax/JSON 场景走请求头。
func TestMiddlewareAcceptsHeaderToken(t *testing.T) {
	app := newApp(t)
	b := newBrowser(t, app)
	tok := strings.TrimSpace(b.get("/form").Body.String())

	r := b.do(http.MethodPost, "/submit", map[string]string{
		"Content-Type":  "application/json",
		csrf.HeaderName: tok,
	}, `{"name":"x"}`)
	if r.Code != http.StatusOK {
		t.Fatalf("请求头令牌应 200，实际 %d: %s", r.Code, r.Body.String())
	}
}

// TestRefreshRotate 令牌轮换后旧令牌失效。
func TestRefreshRotate(t *testing.T) {
	app := newApp(t)
	b := newBrowser(t, app)
	old := strings.TrimSpace(b.get("/form").Body.String())
	newTok := strings.TrimSpace(b.get("/rotate").Body.String())
	if old == newTok {
		t.Fatal("Refresh 应产生新令牌")
	}

	form := url.Values{csrf.FieldName: {old}}
	r := b.do(http.MethodPost, "/submit",
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
		form.Encode())
	if r.Code != http.StatusForbidden {
		t.Fatalf("轮换后旧令牌应 403，实际 %d", r.Code)
	}
	form = url.Values{csrf.FieldName: {newTok}}
	r = b.do(http.MethodPost, "/submit",
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
		form.Encode())
	if r.Code != http.StatusOK {
		t.Fatalf("轮换后新令牌应 200，实际 %d", r.Code)
	}
}

// TestStableAcrossSessions 不同会话的令牌互不相同。
func TestStableAcrossSessions(t *testing.T) {
	app := newApp(t)

	t1 := strings.TrimSpace(newBrowser(t, app).get("/form").Body.String())
	t2 := strings.TrimSpace(newBrowser(t, app).get("/form").Body.String())
	if t1 == t2 {
		t.Fatal("不同会话不应共享令牌")
	}
}
