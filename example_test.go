package rise_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"

	rise "github.com/baibanser/risego-framework"
)

// 最小应用：注册两条路由并直接发起请求。
//
// 这里用 httptest 打到内存，不需要监听端口——测试自己的 handler 时
// 也是同样的方式，不需要起服务。
func Example() {
	app := rise.New()

	app.Get("/hello/:name", func(c *rise.Context) (any, error) {
		return "Hello, " + c.Param("name"), nil
	})

	app.Get("/api/user/:id", func(c *rise.Context) (any, error) {
		return map[string]any{"id": c.InputInt("id")}, nil
	})

	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/hello/rise", nil))
	fmt.Println(rec.Code, rec.Header().Get("Content-Type"))
	fmt.Println(rec.Body.String())

	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/user/7", nil))
	fmt.Println(rec.Code, rec.Header().Get("Content-Type"))
	fmt.Println(rec.Body.String())

	// Output:
	// 200 text/html; charset=utf-8
	// Hello, rise
	// 200 application/json; charset=utf-8
	// {"id":7}
}

// 错误处理：Abort 把状态码带回给统一错误渲染器。
func ExampleAbort() {
	app := rise.New()

	app.Get("/user/:id", func(c *rise.Context) (any, error) {
		if c.Param("id") == "0" {
			return nil, rise.Abort(http.StatusNotFound, "用户不存在")
		}
		return map[string]any{"ok": true}, nil
	})

	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/user/0", nil))
	fmt.Println(rec.Code)
	fmt.Println(rec.Body.String())

	// Output:
	// 404
	// {"code":404,"msg":"用户不存在"}
}

// 命名路由与 URL 反查：改名或改路径时，地址生成跟着走，不用全局搜索。
func ExampleApp_URL() {
	app := rise.New()

	app.Get("/post/:id", func(c *rise.Context) (any, error) {
		return nil, nil
	}).Name("post.show")

	fmt.Println(app.URL("post.show", map[string]any{"id": 7}))
	fmt.Println(app.URL("post.show", map[string]any{"id": 7, "tab": "comments"}))
	fmt.Println(app.URL("post.show", map[string]any{}) != "")

	// Output:
	// /post/7
	// /post/7?tab=comments
	// false
}
