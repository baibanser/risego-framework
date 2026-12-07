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

// Y4 回归：空段路径不得错路由——旧实现里 //user 命中 / 的 handler、
// /user//list 执行 /user 的 handler。单个尾斜杠容忍保持不变。
func TestEmptySegmentNoMisroute(t *testing.T) {
	app := rise.New()
	app.Get("/", func(c *rise.Context) (any, error) { return "ROOT", nil })
	app.Get("/user", func(c *rise.Context) (any, error) { return "USERPAGE", nil })
	app.Get("/user/list", func(c *rise.Context) (any, error) { return "USERLIST", nil })

	for _, p := range []string{"//user", "/user//list", "//user/list", "/user//", "//"} {
		w := do(app, http.MethodGet, p)
		if w.Code != http.StatusNotFound {
			t.Fatalf("空段路径 %q 应 404，实际 %d (%s)", p, w.Code, w.Body.String())
		}
	}
	// 容忍语义不回退
	if w := do(app, http.MethodGet, "/user/"); w.Code != 200 || w.Body.String() != "USERPAGE" {
		t.Fatalf("尾斜杠容忍应保持: %d %s", w.Code, w.Body.String())
	}
}

// 空段路径不得绕过 deny_module_list（F6/Y4 联动）。
func TestEmptySegmentDeniedModuleStill404(t *testing.T) {
	app := rise.New()
	app.Get("/", func(c *rise.Context) (any, error) { return "ROOT", nil })
	app.Get("/common/secret", func(c *rise.Context) (any, error) { return "SECRET", nil })

	w := do(app, http.MethodGet, "//common/secret")
	if w.Code == 200 || strings.Contains(w.Body.String(), "SECRET") {
		t.Fatalf("空段路径不得触达被拒绝的模块路由: %d %s", w.Code, w.Body.String())
	}
}

// Y5 回归：嵌套分组的中间件切片必须与父分组独立——父分组后续 Use
// 不得覆盖子分组已注册的中间件（最坏情形：子路由鉴权裸奔）。
func TestNestedGroupMiddlewareIndependent(t *testing.T) {
	var seen []string
	mw := func(name string) rise.Middleware {
		return func(c *rise.Context, next rise.Next) error {
			seen = append(seen, name)
			return next()
		}
	}

	app := rise.New()
	app.Group("/g", func(g *rise.Group) {
		g.Use(mw("A"))
		g.Use(mw("B"))
		g.Use(mw("C")) // 顺序三次 Use 后 slice 有富余容量（触发共享数组的条件）

		child := g.Group("/sub", nil)
		child.Use(mw("D"))
		g.Use(mw("E")) // 修复前：覆写共享槽位，D 丢失
		child.Get("/x", func(c *rise.Context) (any, error) { return "child", nil })
		g.Get("/p", func(c *rise.Context) (any, error) { return "parent", nil })
	})

	seen = nil
	w := do(app, http.MethodGet, "/g/sub/x")
	if w.Code != 200 {
		t.Fatalf("子路由应命中: %d", w.Code)
	}
	if strings.Join(seen, ",") != "A,B,C,D" {
		t.Fatalf("子分组中间件链应为 [A B C D]，实际 %v（父 Use 覆盖了子中间件）", seen)
	}

	seen = nil
	w = do(app, http.MethodGet, "/g/p")
	if w.Code != 200 {
		t.Fatalf("父路由应命中: %d", w.Code)
	}
	if strings.Join(seen, ",") != "A,B,C,E" {
		t.Fatalf("父分组中间件链应为 [A B C E]，实际 %v", seen)
	}
}

// 空段路径不参与别名匹配（与内核语义一致）。
func TestEmptySegmentNoAliasMatch(t *testing.T) {
	app := rise.New()
	app.Get("/posts/:id", func(c *rise.Context) (any, error) { return "post", nil })
	app.Alias("/a/:id", "/posts/:id")

	if w := do(app, http.MethodGet, "//a/5"); w.Code != http.StatusNotFound {
		t.Fatalf("空段路径不应命中别名: %d %s", w.Code, w.Body.String())
	}
}
