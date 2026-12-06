// 最小可运行应用：验证 M1 的装配、配置、日志与响应协商。
//
//	cd examples/basic && go run .
package main

import (
	"log"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/exception"

	// Trace 面板能力：app.trace=true 且 debug 时 Boot 自动挂载。
	_ "github.com/baibanser/risego-framework/trace"
)

func main() {
	app := rise.New()
	if err := app.Boot(rise.WithBasePath(".")); err != nil {
		log.Fatal(err)
	}
	defer app.Close()

	// 调试模式用带堆栈的 HTML 错误页，生产用 JSON
	app.SetErrorRenderer(&exception.Renderer{Debug: app.IsDebug()})

	app.Get("/", func(c *rise.Context) (any, error) {
		c.Log().Info("index visited", "ip", c.IP())
		return map[string]any{
			"app":    c.Config().String("app.name"),
			"env":    c.Config().String("app.env", "local"),
			"status": "ok",
		}, nil
	})

	app.Get("/hello/:name", func(c *rise.Context) (any, error) {
		return "Hello, " + c.Param("name"), nil
	})

	app.Get("/boom", func(c *rise.Context) (any, error) {
		return nil, rise.Abort(404, "这里故意报错")
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
