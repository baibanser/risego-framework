// Package rise 是一个对齐 ThinkPHP 5.1 心智模型的 Go Web 框架。
//
// 最小应用：
//
//	app := rise.New()
//	if err := app.Boot(rise.WithBasePath(".")); err != nil {
//		log.Fatal(err)
//	}
//	defer app.Close()                       // 必须：释放连接池与日志句柄
//
//	app.Get("/", func(c *rise.Context) (any, error) {
//		return map[string]any{"ok": true}, nil
//	})
//
//	if err := app.Run(); err != nil {       // 地址取 config 的 app.addr
//		log.Fatal(err)
//	}
//
// # handler 的返回值
//
// 返回什么就输出什么，不需要手写响应：
//
//	map / slice / struct  → JSON
//	string                → HTML（转义由模板层负责，见 view/thinktpl）
//	*template.HTML        → HTML 原样输出
//	io.Reader             → 流式透传
//	*rise.Response        → 接管状态码与响应头
//	nil, error            → 交给 ErrorRenderer
//
// # 与 ThinkPHP 的差异
//
// 三处必须改变思维方式的地方（详见 docs/migration-guide.md）：
//
//   - 控制器是单实例。请求状态一律走 *Context，不要放进结构体字段。
//   - 写时复制。链式调用返回新查询，不会修改原对象。
//   - 没有全局门面。Db:: 改为 ctx.DB()，Cache:: 改为 ctx.Cache()，便于测试与多库。
package rise
