// Package route 注册示例博客的全部路由。
//
// 迁移对照（route/route.php）：
//
//	Route::get('post/:id', 'index/Post/show');
//	→ app.Get("/post/:id", post.Show)
package route

import (
	rise "github.com/baibanser/risego-framework"

	"github.com/baibanser/risego-framework/examples/blog/app/blog/controller"
)

// Register 注册路由。所有路由都在这里显式声明——没有反射、没有自动扫描。
func Register(app *rise.App) {
	post := controller.NewPost()

	// 静态段必须先于同层的 :id 注册，否则 /post/new 会被 :id 吃掉。
	app.Get("/post/new", post.New).Name("post.new")
	app.Post("/post", post.Create).Name("post.create")

	app.Get("/", post.Index).Name("post.index")
	app.Get("/post/:id", post.Show).Name("post.show")
	app.Post("/post/:id/delete", post.Delete).Name("post.delete")

	// 迁移对照：Route::miss()
	app.Miss(func(c *rise.Context) (any, error) {
		return nil, rise.Abort(404, "页面不存在: "+c.URL.Path)
	})
}
