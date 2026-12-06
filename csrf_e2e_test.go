package rise_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/http/csrf"
	"github.com/baibanser/risego-framework/risetest"
	"github.com/baibanser/risego-framework/session"
	"github.com/baibanser/risego-framework/validate"
)

// reTokenInput 从页面里提取令牌隐藏域的 value。
var reTokenInput = regexp.MustCompile(`<input type="hidden" name="__token__" value="([0-9a-f]+)"`)

// TestCSRFEndToEnd 走通完整闭环：GET 表单页 → {token} 输出隐藏域 →
// POST 带令牌提交 → 验证器 token 规则放行 → csrf.Refresh 轮换。
//
// 这是 TP 用户最熟悉的路径：不挂中间件时，验证器 token 规则就是主防线；
// c.View 自动注入令牌、c.Validate 自动接基准值，控制器一行都不用多写。
func TestCSRFEndToEnd(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	tpl := `<form method="post">{token}</form>`
	if err := os.WriteFile(filepath.Join(dir, "form.html"), []byte(tpl), 0o644); err != nil {
		t.Fatal(err)
	}

	app := risetest.New(t)
	app.Config().Set("view.dir", dir)

	app.Get("/form", func(c *rise.Context) (any, error) {
		return c.View("form", map[string]any{})
	})
	app.Post("/save", func(c *rise.Context) (any, error) {
		// 验证器规则：__token__ 字段与会话令牌比对（自动注入基准值）
		if err := c.Validate(validate.Rules{"__token__": "token"}); err != nil {
			return nil, err
		}
		csrf.Refresh(c) // 写操作成功后的标准轮换时机
		return "saved", nil
	})

	// 浏览器替身：回放会话 Cookie
	var sid string
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		if body != "" {
			req.Body = io.NopCloser(strings.NewReader(body))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if sid != "" {
			req.AddCookie(&http.Cookie{Name: session.DefaultCookie, Value: sid})
		}
		w := httptest.NewRecorder()
		app.ServeHTTP(w, req)
		if ck := w.Header().Get("Set-Cookie"); ck != "" {
			if i := strings.IndexByte(ck, ';'); i >= 0 {
				ck = ck[:i]
			}
			sid = ck[strings.IndexByte(ck, '=')+1:]
		}
		return w
	}

	// 1. GET 表单页：{token} 应渲染出带值的隐藏域
	r1 := do(http.MethodGet, "/form", "")
	if r1.Code != http.StatusOK {
		t.Fatalf("GET 应 200: %d", r1.Code)
	}
	m := reTokenInput.FindStringSubmatch(r1.Body.String())
	if m == nil {
		t.Fatalf("页面应包含令牌隐藏域: %s", r1.Body.String())
	}
	tok := m[1]

	// 2. POST 带令牌：验证通过
	form := url.Values{csrf.FieldName: {tok}, "name": {"张三"}}
	if r2 := do(http.MethodPost, "/save", form.Encode()); r2.Code != http.StatusOK {
		t.Fatalf("带令牌提交应 200，实际 %d: %s", r2.Code, r2.Body.String())
	}

	// 3. 旧令牌在轮换后失效（同一会话）
	form = url.Values{csrf.FieldName: {tok}, "name": {"张三"}}
	if r3 := do(http.MethodPost, "/save", form.Encode()); r3.Code == http.StatusOK {
		t.Fatal("轮换后旧令牌应验证失败")
	}
}

// TestCSRFMiddlewareWithView 中间件 + 视图注入的组合：GET 惰性生成令牌
// 后，中间件不存在时的 c.View 兜底生成依然成立。
func TestCSRFMiddlewareWithView(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "form.html"), []byte(`[{token}]`), 0o644); err != nil {
		t.Fatal(err)
	}

	app := risetest.New(t)
	app.Config().Set("view.dir", dir)
	app.Use(csrf.Middleware())
	app.Get("/form", func(c *rise.Context) (any, error) {
		return c.View("form", map[string]any{})
	})

	r := app.Client().Get("/form")
	if r.Code != http.StatusOK {
		t.Fatalf("GET 应 200: %d", r.Code)
	}
	if !strings.Contains(r.Body.String(), `name="__token__"`) {
		t.Fatalf("中间件挂载下页面应包含令牌隐藏域: %s", r.Body.String())
	}
}
