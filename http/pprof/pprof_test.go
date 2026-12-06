package pprof_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego-framework"
	risepprof "github.com/baibanser/risego-framework/http/pprof"
	"github.com/baibanser/risego-framework/risetest"
)

// 开启时端点可用，内容是标准库概览页。
func TestEnabled(t *testing.T) {
	app := risetest.New(t)
	app.Use(risepprof.Middleware(risepprof.Options{Enabled: true}))

	app.Get("/elsewhere", func(c *rise.Context) (any, error) {
		return "biz", nil
	})

	r := app.Client().Get("/debug/pprof/")
	if r.Code != 200 {
		t.Fatalf("概览页应 200，得到 %d", r.Code)
	}
	if !strings.Contains(r.Body.String(), "profile") {
		t.Fatalf("概览页应列出各 profile: %.200s", r.Body.String())
	}

	// 概览页之外的正常路由不受影响
	if r := app.Client().Get("/elsewhere"); r.Body.String() != "biz" {
		t.Fatalf("业务路由被 pprof 中间件劫持: %q", r.Body.String())
	}
}

// 禁用时放行给路由，最终 404（未注册该路由）。
func TestDisabled(t *testing.T) {
	app := risetest.New(t)
	app.Use(risepprof.Middleware(risepprof.Options{Enabled: false}))

	r := app.Client().Get("/debug/pprof/")
	if r.Code == 200 {
		t.Fatal("禁用时不应可访问")
	}
}

// cmdline 端点输出进程参数（标准库处理器直接写响应）。
func TestCmdline(t *testing.T) {
	app := risetest.New(t)
	app.Use(risepprof.Middleware(risepprof.Options{Enabled: true}))

	r := app.Client().Get("/debug/pprof/cmdline")
	if r.Code != 200 {
		t.Fatalf("cmdline 应 200，得到 %d", r.Code)
	}
	if strings.TrimSpace(r.Body.String()) == "" {
		t.Fatal("cmdline 输出不应为空")
	}
}
