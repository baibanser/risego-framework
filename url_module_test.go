package rise_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	rise "github.com/baibanser/risego-framework"
)

// ── TP 迁移兼容：url('user/read') 模块寻址反查 ───────────────────────

// 基本形态：命名路由优先，斜杠形式走模块寻址（生成侧宽松，TP parseUrl 语义）。
func TestURLModuleAddressing(t *testing.T) {
	app := rise.New()
	app.Get("/user/read", func(c *rise.Context) (any, error) { return nil, nil })
	app.Get("/user", func(c *rise.Context) (any, error) { return nil, nil })

	cases := []struct {
		addr string
		want string
	}{
		{"user/read", "/user/read"},             // route:gen 注册形态
		{"index/user/read", "/index/user/read"}, // 手写形态（moduleHandler 剥前缀）
		{"user", "/user"},                       // 控制器根
		{"user.read", ""},                       // 点分名未注册 → 仍为空串（不变）
		{"a/b/c/d", ""},                         // 超过三段不是模块地址
		{"", ""},                                // 空地址
	}
	for _, c := range cases {
		if got := app.URL(c.addr); got != c.want {
			t.Fatalf("URL(%q) want %q got %q", c.addr, c.want, got)
		}
	}
}

// 带参数：pathinfo 风格（TP url_common_param=false 默认），并补默认模块前缀
// ——pathinfo 参数依赖 moduleHandler 注入，首段必须是模块。
func TestURLModuleAddressingParams(t *testing.T) {
	app := rise.New()

	if got := app.URL("user/read", map[string]any{"id": 7}); got != "/index/user/read/id/7" {
		t.Fatalf("带参数应生成带模块前缀的 pathinfo 地址: %q", got)
	}
	if got := app.URL("user", map[string]any{"id": 7}); got != "/index/user/index/id/7" {
		t.Fatalf("单段带参数应补默认操作: %q", got)
	}
	// 值含 "/" 的参数走查询串（pathinfo 单段无法往返）
	if got := app.URL("user/read", map[string]any{"f": "a/b"}); got != "/index/user/read?f=a%2Fb" {
		t.Fatalf("含斜杠参数应走查询串: %q", got)
	}
}

// 端到端：生成的地址必须能访问回同一个 handler，参数注入正确。
func TestURLModuleAddressingRoundTrip(t *testing.T) {
	app := rise.New()
	seen := map[string]string{}
	app.Get("/user/read", func(c *rise.Context) (any, error) {
		seen["id"] = c.Param("id")
		return "ok", nil
	})
	srv := httptest.NewServer(app)
	defer srv.Close()

	// 无参数形态
	resp, err := http.Get(srv.URL + app.URL("user/read"))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("生成的地址应可访问: code=%d err=%v", statusOr(resp), err)
	}
	resp.Body.Close()

	// 带参数形态：/index/user/read/id/7 → moduleHandler 剥前缀 + 注入 id
	resp2, err := http.Get(srv.URL + app.URL("user/read", map[string]any{"id": 7}))
	if err != nil || resp2.StatusCode != http.StatusOK {
		t.Fatalf("带参数地址应可访问: code=%d err=%v", statusOr(resp2), err)
	}
	resp2.Body.Close()
	if seen["id"] != "7" {
		t.Fatalf("pathinfo 参数应注入 routeVars: %q", seen["id"])
	}
}

// ── F10 迁移修复：405 内容协商 ───────────────────────────────────────

func setup405(t *testing.T) *httptest.Server {
	t.Helper()
	app := rise.New()
	app.Get("/only-get", func(c *rise.Context) (any, error) { return "ok", nil })
	return httptest.NewServer(app)
}

// 浏览器（Accept: text/html）拿 HTML 错误页——对齐 TP。
func Test405HTMLForBrowser(t *testing.T) {
	srv := setup405(t)
	defer srv.Close()

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/only-get", nil)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("应 405，实际 %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("浏览器应拿 HTML，实际 Content-Type %s", ct)
	}
	if allow := resp.Header.Get("Allow"); allow != "GET, HEAD" {
		t.Fatalf("Allow 头应保留: %q", allow)
	}
	body := readAll(t, resp)
	if !strings.Contains(body, "only-get") || !strings.Contains(body, "POST") {
		t.Fatalf("错误页应包含路径与方法: %s", body[:min(len(body), 300)])
	}
}

// API 客户端（默认无 Accept / application/json / AJAX）仍拿 JSON。
func Test405JSONForAPIClients(t *testing.T) {
	srv := setup405(t)
	defer srv.Close()

	cases := []struct {
		desc   string
		setHdr func(*http.Request)
	}{
		{"无 Accept 头", func(r *http.Request) {}},
		{"application/json", func(r *http.Request) { r.Header.Set("Accept", "application/json") }},
		{"AJAX + text/html", func(r *http.Request) {
			r.Header.Set("Accept", "text/html")
			r.Header.Set("X-Requested-With", "XMLHttpRequest")
		}},
	}
	for _, c := range cases {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/only-get", nil)
		c.setHdr(req)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body := readAll(t, resp)
		resp.Body.Close()
		if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "application/json") {
			t.Fatalf("%s: 应拿 JSON，实际 Content-Type %s", c.desc, ct)
		}
		if !strings.Contains(body, "method not allowed") {
			t.Fatalf("%s: JSON 体不符: %s", c.desc, body)
		}
	}
}

// OPTIONS 语义不变（204 + Allow）。
func Test405OptionsUnchanged(t *testing.T) {
	srv := setup405(t)
	defer srv.Close()

	req, _ := http.NewRequest(http.MethodOptions, srv.URL+"/only-get", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("OPTIONS 应 204，实际 %d", resp.StatusCode)
	}
	if allow := resp.Header.Get("Allow"); allow != "GET, HEAD" {
		t.Fatalf("Allow 头应保留: %q", allow)
	}
}

func statusOr(resp *http.Response) int {
	if resp == nil {
		return -1
	}
	return resp.StatusCode
}

func readAll(t *testing.T, resp *http.Response) string {
	t.Helper()
	var b strings.Builder
	buf := make([]byte, 1024)
	for {
		n, err := resp.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return b.String()
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
