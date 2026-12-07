// Package pprof 挂载 Go 标准库的 net/http/pprof 诊断端点。
//
//	app.Use(risepprof.Middleware(risepprof.Options{Enabled: a.IsDebug()}))
//
// 端点固定在 /debug/pprof/（net/http/pprof 的处理器内部硬编码了这个
// 前缀做子路径分发，改前缀会导致 profile/trace 404），包括：
//
//	/debug/pprof/            概览页（各 profile 的链接）
//	/debug/pprof/profile     CPU 采样（?seconds=N，默认 30）
//	/debug/pprof/heap        堆内存（Index 内部转发到 lookup 处理器）
//	/debug/pprof/goroutine   协程栈
//	/debug/pprof/cmdline     启动参数
//	/debug/pprof/symbol      符号解析
//	/debug/pprof/trace       执行跟踪（?seconds=N）
//
// 默认不启用——pprof 会暴露进程内部信息（内存布局、协程栈、环境参数），
// 挂到公网等于递给攻击者一份侦察报告。只在 debug 环境或内网管理口开启；
// 若必须在外网使用，请在它前面套一层鉴权中间件。
package pprof

import (
	"net/http"
	"net/http/pprof"
	"strings"

	"github.com/baibanser/risego-framework"
)

// Options 是 pprof 中间件的配置。
type Options struct {
	// Enabled 控制端点是否可访问。禁用时请求直接放行给路由
	// （没有注册 /debug/pprof 路由，自然是 404）。
	Enabled bool
}

// pprofMux 把标准库的 pprof 处理器挂到独立的 mux 上，
// 不污染 http.DefaultServeMux（应用可能还有其他用途）。
var pprofMux = func() *http.ServeMux {
	m := http.NewServeMux()
	m.HandleFunc("/debug/pprof/", pprof.Index)
	m.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	m.HandleFunc("/debug/pprof/profile", pprof.Profile)
	m.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	m.HandleFunc("/debug/pprof/trace", pprof.Trace)
	return m
}()

// Middleware 返回 pprof 中间件。
//
// 命中 /debug/pprof 前缀时直接由标准库处理器写响应，并走
// ErrResponseWritten 短路 serve 的后续输出——与缓存命中同一官方通道。
func Middleware(opts Options) rise.Middleware {
	return func(c *rise.Context, next rise.Next) error {
		// 前缀匹配必须含路径边界：只写 "/debug/pprof" 会吞掉
		// /debug/pprof-evil 这类无关路径，用户拿到的是 pprof mux 的
		// 404 而不是路由自己的 404，排查时容易看错方向。
		p := c.URL.Path
		if !opts.Enabled || (p != "/debug/pprof" && !strings.HasPrefix(p, "/debug/pprof/")) {
			return next()
		}
		pprofMux.ServeHTTP(c.Writer, c.Request)
		return rise.ErrResponseWritten
	}
}
