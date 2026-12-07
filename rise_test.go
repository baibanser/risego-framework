package rise_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	rise "github.com/baibanser/risego-framework"
)

// S4：响应协商。控制器返回什么，框架就输出什么。
func TestNegotiate(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
	}

	cases := []struct {
		name       string
		in         any
		wantStatus int
		wantType   string
		wantBody   string
	}{
		{"nil → 204", nil, 204, "", ""},
		{"字符串 → HTML", "hello", 200, rise.TypeHTML, "hello"},
		{"结构体 → JSON", payload{Name: "a"}, 200, rise.TypeJSON, `{"name":"a"}`},
		{"map → JSON", map[string]any{"a": 1}, 200, rise.TypeJSON, `{"a":1}`},
		{"切片 → JSON", []int{1, 2}, 200, rise.TypeJSON, `[1,2]`},
		{"字节 → 二进制", []byte("raw"), 200, rise.TypeBin, "raw"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resp, err := rise.Negotiate(c.in)
			if err != nil {
				t.Fatal(err)
			}
			if resp.Status != c.wantStatus {
				t.Fatalf("状态码 want %d got %d", c.wantStatus, resp.Status)
			}
			if c.wantType != "" && resp.ContentType != c.wantType {
				t.Fatalf("Content-Type want %s got %s", c.wantType, resp.ContentType)
			}
			if string(resp.Body) != c.wantBody {
				t.Fatalf("body want %q got %q", c.wantBody, string(resp.Body))
			}
		})
	}
}

// 显式返回 *Response 时，协商不干预。
func TestNegotiateResponsePassthrough(t *testing.T) {
	custom := rise.JSON(map[string]any{"ok": true}, 201)
	got, err := rise.Negotiate(custom)
	if err != nil {
		t.Fatal(err)
	}
	if got != custom {
		t.Fatal("应原样返回 *Response")
	}
}

// 控制器：方法值直接满足 rise.Handler，零反射、编译期类型检查。
type UserController struct{}

func (c *UserController) Index(ctx *rise.Context) (any, error) {
	return "index page", nil
}

func (c *UserController) Read(ctx *rise.Context) (any, error) {
	return map[string]any{"action": "read", "id": ctx.InputString("id")}, nil
}

func (c *UserController) Save(ctx *rise.Context) (any, error) {
	return nil, rise.Abort(400, "name required")
}

func newApp() *rise.App {
	app := rise.New()
	ctl := &UserController{}

	// 显式注册：一行一个方法，签名不符在编译期就报错
	app.Get("/user", ctl.Index)
	app.Get("/user/index", ctl.Index)
	app.Get("/user/read", ctl.Read)
	app.Post("/user/save", ctl.Save)

	app.Get("/ping", func(c *rise.Context) (any, error) { return "pong", nil })
	app.Get("/user/:id", func(c *rise.Context) (any, error) {
		return map[string]any{"id": c.Param("id")}, nil
	})
	return app
}

func do(app http.Handler, method, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	w := httptest.NewRecorder()
	app.ServeHTTP(w, req)
	return w
}

func TestMethodValueRouting(t *testing.T) {
	app := newApp()

	cases := []struct {
		method string
		path   string
		code   int
		body   string
	}{
		{http.MethodGet, "/user", 200, "index page"},
		{http.MethodGet, "/user/index", 200, "index page"},
		{http.MethodGet, "/user/read?id=7", 200, `{"action":"read","id":"7"}`},
		{http.MethodPost, "/user/save", 400, `{"code":400,"msg":"name required"}`},
	}

	for _, c := range cases {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			w := do(app, c.method, c.path)
			if w.Code != c.code {
				t.Fatalf("状态码 want %d got %d body=%s", c.code, w.Code, w.Body.String())
			}
			if strings.TrimSpace(w.Body.String()) != c.body {
				t.Fatalf("body want %q got %q", c.body, w.Body.String())
			}
		})
	}
}

// 方法隔离：GET 注册的路由不能被 POST 执行，且应返回 405 而不是 404。
func TestMethodIsolation(t *testing.T) {
	app := newApp()
	w := do(app, http.MethodPost, "/user/read")
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST 命中 GET 路由应 405，实际 %d", w.Code)
	}
	if !strings.Contains(w.Header().Get("Allow"), "GET") {
		t.Fatalf("Allow 头缺失: %q", w.Header().Get("Allow"))
	}
}

func TestRouteParam(t *testing.T) {
	app := newApp()
	w := do(app, http.MethodGet, "/user/42")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"42"`) {
		t.Fatalf("路径参数未生效: code=%d body=%s", w.Code, w.Body.String())
	}
}

func TestRouteNotFound(t *testing.T) {
	app := newApp()
	w := do(app, http.MethodGet, "/nope")
	if w.Code != 404 {
		t.Fatalf("期望 404，实际 %d", w.Code)
	}
}

func TestMissRoute(t *testing.T) {
	app := rise.New()
	app.Miss(func(c *rise.Context) (any, error) {
		return map[string]any{"miss": true}, nil
	})
	w := do(app, http.MethodGet, "/anything")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "miss") {
		t.Fatalf("MISS 路由未生效: %d %s", w.Code, w.Body.String())
	}
}

// 中间件顺序：先注册的先执行，且能在 handler 前后插入逻辑。
func TestMiddlewareOrder(t *testing.T) {
	var trace []string

	app := rise.New()
	app.Use(func(c *rise.Context, next rise.Next) error {
		trace = append(trace, "before-1")
		err := next()
		trace = append(trace, "after-1")
		return err
	})
	app.Use(func(c *rise.Context, next rise.Next) error {
		trace = append(trace, "before-2")
		err := next()
		trace = append(trace, "after-2")
		return err
	})
	app.Get("/x", func(c *rise.Context) (any, error) {
		trace = append(trace, "handler")
		return "ok", nil
	})

	do(app, http.MethodGet, "/x")

	want := []string{"before-1", "before-2", "handler", "after-2", "after-1"}
	if len(trace) != len(want) {
		t.Fatalf("want %v got %v", want, trace)
	}
	for i := range want {
		if trace[i] != want[i] {
			t.Fatalf("中间件顺序错误\nwant %v\n got %v", want, trace)
		}
	}
}

func TestGroupMiddleware(t *testing.T) {
	app := rise.New()
	app.Group("/admin", func(g *rise.Group) {
		g.Use(func(c *rise.Context, next rise.Next) error {
			return rise.Abort(401, "auth required")
		})
		g.Get("/dashboard", func(c *rise.Context) (any, error) { return "ok", nil })
	})
	app.Get("/public", func(c *rise.Context) (any, error) { return "ok", nil })

	if w := do(app, http.MethodGet, "/admin/dashboard"); w.Code != 401 {
		t.Fatalf("分组中间件未生效: %d", w.Code)
	}
	if w := do(app, http.MethodGet, "/public"); w.Code != 200 {
		t.Fatalf("分组外路由不应受影响: %d", w.Code)
	}
}

// handler panic 应被框架兜住：客户端拿到统一 500，而不是连接重置；
// panic 一个 HttpError 时应映射出它的状态码。
func TestPanicRecovery(t *testing.T) {
	app := rise.New()
	app.Get("/boom", func(c *rise.Context) (any, error) {
		panic("boom")
	})
	app.Get("/boom-abort", func(c *rise.Context) (any, error) {
		panic(rise.Abort(418, "teapot"))
	})

	w := do(app, http.MethodGet, "/boom")
	if w.Code != 500 {
		t.Fatalf("panic 应兜底为 500，实际 %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "boom") {
		t.Fatalf("500 页不应泄漏 panic 内容: %s", w.Body.String())
	}

	w = do(app, http.MethodGet, "/boom-abort")
	if w.Code != 418 {
		t.Fatalf("panic(HttpError) 应映射状态码，实际 %d", w.Code)
	}

	// panic 后进程仍能正常服务后续请求
	w = do(app, http.MethodGet, "/boom")
	if w.Code != 500 {
		t.Fatalf("panic 后续请求应正常兜底: %d", w.Code)
	}
}
