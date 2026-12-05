// S3：验证控制器自动注册 + 路由匹配 + 参数传递。
//
//	go run ./spikes/s3_router
package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"time"

	rise "github.com/baibanser/risego-framework"
)

type UserController struct{}

func (c *UserController) Index(ctx *rise.Context) (any, error) {
	return "用户列表页", nil
}

func (c *UserController) Read(ctx *rise.Context) (any, error) {
	return map[string]any{"action": "read", "id": ctx.InputString("id")}, nil
}

func (c *UserController) Save(ctx *rise.Context) (any, error) {
	return nil, rise.Abort(400, "name required")
}

func (c *UserController) UserInfo(ctx *rise.Context) any {
	return map[string]any{"action": "user_info"}
}

func main() {
	app := rise.New()
	// 只写一行，就把控制器里所有合法方法挂成了路由
	paths := app.Controller("/user", &UserController{})

	fmt.Println("── 自动注册的路由 ──────────────────────")
	for _, p := range paths {
		fmt.Printf("  ANY %s\n", p)
	}

	app.Get("/article/:id/comment/:cid", func(ctx *rise.Context) (any, error) {
		return map[string]any{"article": ctx.Param("id"), "comment": ctx.Param("cid")}, nil
	})

	fmt.Println("\n── 请求调度 ────────────────────────────")
	reqs := []struct{ method, path string }{
		{http.MethodGet, "/user"},
		{http.MethodGet, "/user/read?id=7"},
		{http.MethodPost, "/user/save"},
		{http.MethodGet, "/user/user_info"},
		{http.MethodGet, "/article/9/comment/88"},
		{http.MethodGet, "/nope"},
	}

	for _, r := range reqs {
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest(r.method, r.path, nil))
		fmt.Printf("%-5s %-24s → %d  %s\n", r.method, r.path, w.Code, w.Body.String())
	}

	// 反射注册的成本：启动期扫描一次，运行期仍需 reflect.Value.Call
	fmt.Println("\n── 注册开销 ────────────────────────────")
	start := time.Now()
	for range 1000 {
		a := rise.New()
		a.Controller("/user", &UserController{})
	}
	fmt.Printf("1000 次注册耗时: %v（平均 %v/次）\n", time.Since(start), time.Since(start)/1000)
}
