// S3：控制器路由的最终形态——显式注册 + 方法值，零反射。
//
//	go run ./spikes/s3_router
//
// F3 决策（B 打底 + C 收尾，不做反射调度）后：
//   - 控制器方法签名必须严格是 func(*rise.Context) (any, error)，
//     方法值可直接赋给 rise.Handler，签名不符在编译期就报错；
//   - 每个方法一行注册，M7 的代码生成会产出同样的代码，用户不必手写。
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

func (c *UserController) UserInfo(ctx *rise.Context) (any, error) {
	return map[string]any{"action": "user_info"}, nil
}

// registerUserRoutes 就是 M7 代码生成会产出的东西：
// 一个普通函数，把所有方法挂到路由上，没有反射、没有运行时扫描。
func registerUserRoutes(app *rise.App, ctl *UserController, prefix string) {
	app.Get(prefix, ctl.Index)
	app.Get(prefix+"/index", ctl.Index)
	app.Get(prefix+"/read", ctl.Read)
	app.Post(prefix+"/save", ctl.Save)
	app.Get(prefix+"/user_info", ctl.UserInfo)
}

func main() {
	app := rise.New()
	registerUserRoutes(app, &UserController{}, "/user")

	app.Get("/article/:id/comment/:cid", func(ctx *rise.Context) (any, error) {
		return map[string]any{"article": ctx.Param("id"), "comment": ctx.Param("cid")}, nil
	})

	fmt.Println("── 注册的路由（全部显式，无反射）────────")
	fmt.Println("  GET  /user")
	fmt.Println("  GET  /user/index")
	fmt.Println("  GET  /user/read")
	fmt.Println("  POST /user/save")
	fmt.Println("  GET  /user/user_info")
	fmt.Println("  GET  /article/:id/comment/:cid")

	fmt.Println("\n── 请求调度 ────────────────────────────")
	reqs := []struct{ method, path string }{
		{http.MethodGet, "/user"},
		{http.MethodGet, "/user/read?id=7"},
		{http.MethodPost, "/user/save"},
		{http.MethodGet, "/user/user_info"},
		{http.MethodGet, "/article/9/comment/88"},
		{http.MethodPost, "/user/read"},
		{http.MethodGet, "/nope"},
	}

	for _, r := range reqs {
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest(r.method, r.path, nil))
		fmt.Printf("%-5s %-24s → %d  %s\n", r.method, r.path, w.Code, w.Body.String())
	}

	// 注册成本：纯 map 写入，无反射
	fmt.Println("\n── 注册开销（对比 M0 的反射版 4.9µs）────")
	start := time.Now()
	for range 1000 {
		a := rise.New()
		registerUserRoutes(a, &UserController{}, "/user")
	}
	elapsed := time.Since(start)
	fmt.Printf("1000 次注册耗时: %v（平均 %v/次）\n", elapsed, elapsed/1000)
}
