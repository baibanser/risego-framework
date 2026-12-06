// Package route 注册商店的全部路由。
package route

import (
	rise "github.com/baibanser/risego-framework"

	adminctl "github.com/baibanser/risego-framework/examples/shop/app/admin/controller"
	"github.com/baibanser/risego-framework/examples/shop/app/shop/controller"
	"github.com/baibanser/risego-framework/examples/shop/middleware"
)

// Register 注册路由。全部显式声明，没有反射、没有自动扫描。
func Register(app *rise.App) {
	product := controller.NewProduct()
	order := controller.NewOrder()
	auth := adminctl.NewAuth()

	// 静态段先于 :id 注册，避免 /orders 被 /order/:id 吃掉
	app.Get("/orders", order.Index).Name("order.index")
	app.Get("/order/:id", order.Show).Name("order.show")
	app.Post("/order", order.Create).Name("order.create")

	app.Get("/product/:id", product.Show).Name("product.show")
	app.Get("/", product.Index).Name("product.index")

	// 后台：登录页在保护范围外
	app.Get("/admin/login", auth.LoginPage).Name("admin.login")
	app.Post("/admin/login", auth.Login).Name("admin.login.post")
	app.Get("/admin/logout", auth.Logout).Name("admin.logout")

	app.Group("/admin", func(g *rise.Group) {
		g.Use(middleware.RequireAdmin)
		g.Get("/orders", auth.Orders).Name("admin.orders")
	})
}
