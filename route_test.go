package rise_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	rise "github.com/baibanser/risego-framework"
)

// M2：命名路由与 URL 反查。
func TestNamedRouteURL(t *testing.T) {
	app := rise.New()
	app.Get("/user/:id", func(c *rise.Context) (any, error) { return nil, nil }).Name("user.read")
	app.Get("/article/:id/comment/:cid", func(c *rise.Context) (any, error) { return nil, nil }).Name("comment.show")
	app.Get("/about", func(c *rise.Context) (any, error) { return nil, nil }).Name("about")

	cases := []struct {
		name   string
		params map[string]any
		want   string
	}{
		{"user.read", map[string]any{"id": 7}, "/user/7"},
		{"user.read", map[string]any{"id": 7, "tab": "info"}, "/user/7?tab=info"},
		{"comment.show", map[string]any{"id": 1, "cid": 2}, "/article/1/comment/2"},
		{"about", nil, "/about"},
		{"user.read", nil, ""}, // 缺参数
		{"not.exist", nil, ""}, // 未命名
	}

	for _, c := range cases {
		got := app.URL(c.name, c.params)
		if got != c.want {
			t.Fatalf("URL(%q) want %q got %q", c.name, c.want, got)
		}
	}
}

// 分组内的路由也能命名并反查。
func TestNamedRouteInGroup(t *testing.T) {
	app := rise.New()
	app.Group("/admin", func(g *rise.Group) {
		g.Get("/user/:id/edit", func(c *rise.Context) (any, error) { return nil, nil }).Name("admin.user.edit")
	})

	if got := app.URL("admin.user.edit", map[string]any{"id": 3}); got != "/admin/user/3/edit" {
		t.Fatalf("分组路由反查失败: %q", got)
	}
}

// 路径存在但方法不对 → 405 + Allow 头，而不是 404。
func TestMethodNotAllowed(t *testing.T) {
	app := rise.New()
	app.Get("/user", func(c *rise.Context) (any, error) { return "ok", nil })
	app.Post("/user", func(c *rise.Context) (any, error) { return "created", nil })

	w := do(app, http.MethodDelete, "/user")
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("期望 405，实际 %d", w.Code)
	}
	allow := w.Header().Get("Allow")
	if !strings.Contains(allow, "GET") || !strings.Contains(allow, "POST") {
		t.Fatalf("Allow 头不完整: %q", allow)
	}
}

// OPTIONS 自动响应，返回 Allow 头与 204。
func TestOptions(t *testing.T) {
	app := rise.New()
	app.Get("/user", func(c *rise.Context) (any, error) { return "ok", nil })

	w := do(app, http.MethodOptions, "/user")
	if w.Code != http.StatusNoContent {
		t.Fatalf("期望 204，实际 %d", w.Code)
	}
	if w.Header().Get("Allow") == "" {
		t.Fatal("OPTIONS 应返回 Allow 头")
	}
}

// 完全不存在的方法路径仍是 404。
func TestUnknownPathStill404(t *testing.T) {
	app := rise.New()
	app.Get("/user", func(c *rise.Context) (any, error) { return "ok", nil })

	if w := do(app, http.MethodPost, "/nope"); w.Code != 404 {
		t.Fatalf("不存在的路径应 404，实际 %d", w.Code)
	}
}

// Routes 返回全部注册信息（route:list 的数据源）。
func TestRoutesIntrospection(t *testing.T) {
	app := rise.New()
	app.Get("/a", func(c *rise.Context) (any, error) { return nil, nil }).Name("a")
	app.Post("/b", func(c *rise.Context) (any, error) { return nil, nil })
	app.Group("/admin", func(g *rise.Group) {
		g.Get("/c", func(c *rise.Context) (any, error) { return nil, nil })
	})

	routes := app.Routes()
	if len(routes) != 3 {
		t.Fatalf("期望 3 条路由，实际 %d", len(routes))
	}
	if routes[0].Path != "/a" || routes[0].Method != "GET" || routes[0].Name != "a" {
		t.Fatalf("路由信息不符: %+v", routes[0])
	}
	if routes[2].Path != "/admin/c" {
		t.Fatalf("分组路由路径不符: %+v", routes[2])
	}
}

// 参数绑定：表单 + 路径变量混用。
func TestContextBind(t *testing.T) {
	type req struct {
		Name string `form:"name"`
		Age  int    `form:"age"`
	}

	app := rise.New()
	app.Post("/user/:id", func(c *rise.Context) (any, error) {
		var r req
		if err := c.Bind(&r); err != nil {
			return nil, rise.Abort(400, err.Error())
		}
		return map[string]any{"id": c.Param("id"), "name": r.Name, "age": r.Age}, nil
	})

	w := doPost(app, "/user/9", "name=张三&age=20")
	if w.Code != 200 {
		t.Fatalf("状态码 %d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, `"id":"9"`) || !strings.Contains(body, `"name":"张三"`) || !strings.Contains(body, `"age":20`) {
		t.Fatalf("绑定结果不符: %s", body)
	}
}

func TestContextBindError(t *testing.T) {
	type req struct {
		Age int `form:"age"`
	}

	app := rise.New()
	app.Post("/x", func(c *rise.Context) (any, error) {
		var r req
		if err := c.Bind(&r); err != nil {
			return nil, rise.Abort(422, err.Error())
		}
		return r, nil
	})

	w := doPost(app, "/x", "age=abc")
	if w.Code != 422 {
		t.Fatalf("绑定失败应返回 422，实际 %d (%s)", w.Code, w.Body.String())
	}
}

func doPost(app http.Handler, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	app.ServeHTTP(w, req)
	return w
}
