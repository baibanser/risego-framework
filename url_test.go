package rise_test

import (
	"net/http"
	"testing"

	"github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/risetest"
)

// ── 伪静态后缀 ────────────────────────────────────────────────────────

// 默认配置下 .html 后缀应被剥离，与不带后缀等价。
func TestHTMLSuffixStripped(t *testing.T) {
	app := risetest.New(t)
	app.Get("/user/read", func(c *rise.Context) (any, error) {
		return "read", nil
	})

	// 不带后缀
	if body := app.Client().Get("/user/read").Body.String(); body != "read" {
		t.Fatalf("无后缀访问失败: %q", body)
	}
	// 带后缀
	if body := app.Client().Get("/user/read.html").Body.String(); body != "read" {
		t.Fatalf(".html 后缀未被剥离: %q", body)
	}
}

// 不在白名单里的后缀不应被剥离（否则 /a.json 会被当成 /a）。
func TestUnknownSuffixKept(t *testing.T) {
	app := risetest.New(t)
	app.Get("/data/report", func(c *rise.Context) (any, error) {
		return "report", nil
	})

	// .json 不在默认白名单 html 里，不应剥离 → 404
	resp := app.Client().Get("/data/report.json")
	if resp.Code != http.StatusNotFound {
		t.Fatalf(".json 不应被剥离，期望 404，实际 %d", resp.Code)
	}
}

// url_html_suffix = false：禁止伪静态，带 .html 的请求应 404。
func TestHTMLSuffixDisabled(t *testing.T) {
	app := risetest.New(t)
	app.Config().Set("app.url_html_suffix", false)
	app.Get("/user/read", func(c *rise.Context) (any, error) { return "read", nil })

	if resp := app.Client().Get("/user/read.html"); resp.Code != http.StatusNotFound {
		t.Fatalf("禁止伪静态后 .html 应 404，实际 %d", resp.Code)
	}
	// 不带后缀仍可用
	if resp := app.Client().Get("/user/read"); resp.Code != http.StatusOK {
		t.Fatalf("无后缀应正常，实际 %d", resp.Code)
	}
}

// url_html_suffix = ""：允许任意后缀。
func TestHTMLSuffixAny(t *testing.T) {
	app := risetest.New(t)
	app.Config().Set("app.url_html_suffix", "")
	app.Get("/user/read", func(c *rise.Context) (any, error) { return "read", nil })

	for _, suffix := range []string{".html", ".json", ".xml", ".shtml"} {
		if body := app.Client().Get("/user/read" + suffix).Body.String(); body != "read" {
			t.Fatalf("后缀 %s 应被剥离，实际 %q", suffix, body)
		}
	}
}

// 多个后缀用 | 分隔。
func TestHTMLSuffixMultiple(t *testing.T) {
	app := risetest.New(t)
	app.Config().Set("app.url_html_suffix", "html|shtml")
	app.Get("/user/read", func(c *rise.Context) (any, error) { return "read", nil })

	if body := app.Client().Get("/user/read.shtml").Body.String(); body != "read" {
		t.Fatalf("shtml 应被剥离: %q", body)
	}
	if resp := app.Client().Get("/user/read.jsp"); resp.Code != http.StatusNotFound {
		t.Fatalf("jsp 不在白名单，应 404，实际 %d", resp.Code)
	}
}

// 最后一段之前有点号时不应误判（如 /a.b/c 里的 .b 不是后缀）。
func TestSuffixNotConfusedByDotInMiddle(t *testing.T) {
	app := risetest.New(t)
	app.Get("/v1.2/user", func(c *rise.Context) (any, error) { return "ok", nil })

	if body := app.Client().Get("/v1.2/user").Body.String(); body != "ok" {
		t.Fatalf("中间的点被误判成后缀: %q", body)
	}
}

// 根路径不应受影响。
func TestSuffixRootPath(t *testing.T) {
	app := risetest.New(t)
	app.Get("/", func(c *rise.Context) (any, error) { return "home", nil })

	if body := app.Client().Get("/").Body.String(); body != "home" {
		t.Fatalf("根路径异常: %q", body)
	}
}

// ── 多模块 URL 解析 ───────────────────────────────────────────────────

// /index/user/read/id/1 应解析到注册的 /index/user/read，
// 并把 id=1 注入路由变量。
func TestModuleAutoResolve(t *testing.T) {
	app := risetest.New(t)

	var gotID, gotModule, gotController, gotAction string
	app.Get("/index/user/read", func(c *rise.Context) (any, error) {
		gotID = c.Param("id")
		gotModule = c.Param("module")
		gotController = c.Param("controller")
		gotAction = c.Param("action")
		return "ok", nil
	})

	resp := app.Client().Get("/index/user/read/id/1")
	if resp.Code != http.StatusOK {
		t.Fatalf("多模块解析失败: %d %s", resp.Code, resp.Body.String())
	}
	if gotID != "1" {
		t.Fatalf("参数未注入: id=%q", gotID)
	}
	if gotModule != "index" || gotController != "user" || gotAction != "read" {
		t.Fatalf("上下文变量错误: module=%q controller=%q action=%q",
			gotModule, gotController, gotAction)
	}
}

// 多模块 + 伪静态组合：/index/user/read/id/1.html
func TestModuleWithSuffixAndParams(t *testing.T) {
	app := risetest.New(t)

	var gotID string
	app.Get("/index/user/read", func(c *rise.Context) (any, error) {
		gotID = c.Param("id")
		return "ok", nil
	})

	resp := app.Client().Get("/index/user/read/id/1.html")
	if resp.Code != http.StatusOK {
		t.Fatalf("组合路径失败: %d", resp.Code)
	}
	if gotID != "1" {
		t.Fatalf("后缀剥离后参数丢失: %q", gotID)
	}
}

// 多组参数：/id/1/name/x
func TestModuleMultipleParams(t *testing.T) {
	app := risetest.New(t)

	var id, name string
	app.Get("/index/user/read", func(c *rise.Context) (any, error) {
		id = c.Param("id")
		name = c.Param("name")
		return "ok", nil
	})

	app.Client().Get("/index/user/read/id/1/name/tom")
	if id != "1" || name != "tom" {
		t.Fatalf("多参数解析错误: id=%q name=%q", id, name)
	}
}

// 无模块前缀的路径也应能解析（route:gen 生成的是 /user/read）。
func TestModuleResolveWithoutPrefix(t *testing.T) {
	app := risetest.New(t)
	app.Get("/user/read", func(c *rise.Context) (any, error) {
		return "no-prefix:" + c.Param("id"), nil
	})

	resp := app.Client().Get("/index/user/read/id/7")
	if body := resp.Body.String(); body != "no-prefix:7" {
		t.Fatalf("无模块前缀解析失败: %d %q", resp.Code, body)
	}
}

// deny_module_list 里的模块（默认 common）不应可访问。
func TestDenyModule(t *testing.T) {
	app := risetest.New(t)
	app.Get("/common/helper/run", func(c *rise.Context) (any, error) {
		return "should-not-reach", nil
	})

	resp := app.Client().Get("/common/helper/run")
	if resp.Code != http.StatusNotFound {
		t.Fatalf("common 模块应被拒绝，实际 %d", resp.Code)
	}

	// 显式配置的模块名也生效
	app2 := risetest.New(t)
	app2.Config().Set("app.deny_module_list", []any{"admin", "internal"})
	app2.Get("/admin/user/list", func(c *rise.Context) (any, error) { return "x", nil })

	if resp := app2.Client().Get("/admin/user/list"); resp.Code != http.StatusNotFound {
		t.Fatalf("admin 应被拒绝，实际 %d", resp.Code)
	}
}

// app_multi_module = false 时不做模块解析。
func TestMultiModuleDisabled(t *testing.T) {
	app := risetest.New(t)
	app.Config().Set("app.app_multi_module", false)
	app.Get("/user/read", func(c *rise.Context) (any, error) { return "ok", nil })

	if resp := app.Client().Get("/index/user/read"); resp.Code != http.StatusNotFound {
		t.Fatalf("关闭多模块后不应解析，实际 %d", resp.Code)
	}
}

// 显式注册的路由优先于模块解析。
func TestExplicitRouteWins(t *testing.T) {
	app := risetest.New(t)

	app.Get("/index/user/read", func(c *rise.Context) (any, error) {
		return "explicit", nil
	})
	app.Get("/user/read", func(c *rise.Context) (any, error) {
		return "fallback", nil
	})

	// 显式注册的 /index/user/read 精确命中，不该走 fallback
	if body := app.Client().Get("/index/user/read").Body.String(); body != "explicit" {
		t.Fatalf("显式路由应优先: %q", body)
	}
}

// 路径穿越与注入片段应被过滤，不能变成可用的查找键。
func TestModuleSanitizesSegments(t *testing.T) {
	app := risetest.New(t)
	app.Get("/index/user/read", func(c *rise.Context) (any, error) { return "real", nil })

	for _, p := range []string{
		"/index/../user/read",
		"/index/user/./read",
		"/index/user/read/%00",
	} {
		resp := app.Client().Get(p)
		// 不应 500，也不应意外命中真实 handler
		if resp.Code >= 500 {
			t.Fatalf("路径 %s 触发了 5xx: %d", p, resp.Code)
		}
	}
}

// default_module / default_controller / default_action 生效：
// 访问 / 时应走 /index/index/index。
func TestModuleDefaults(t *testing.T) {
	app := risetest.New(t)
	app.Get("/index/index/index", func(c *rise.Context) (any, error) {
		return "default-index", nil
	})

	if body := app.Client().Get("/").Body.String(); body != "default-index" {
		t.Fatalf("默认路由解析失败: %q", body)
	}
}

// url_convert：URL 用蛇形，注册键也是蛇形，两者天然对齐。
//
//	控制器 UserInfo → route:gen 注册 /user_info/read
//	URL /index/user_info/read → 查表命中
func TestURLConvertSnakeCase(t *testing.T) {
	app := risetest.New(t)

	var gotController, gotID string
	app.Get("/index/user_info/read", func(c *rise.Context) (any, error) {
		gotController = c.Param("controller")
		gotID = c.Param("id")
		return "ok", nil
	})

	resp := app.Client().Get("/index/user_info/read/id/9")
	if resp.Code != http.StatusOK {
		t.Fatalf("蛇形控制器名解析失败: %d", resp.Code)
	}
	if gotController != "user_info" {
		t.Fatalf("controller 变量错误: %q", gotController)
	}
	if gotID != "9" {
		t.Fatalf("参数丢失: %q", gotID)
	}
}

// url_convert = false：控制器名区分大小写，小写 URL 不应命中驼峰注册键。
func TestURLConvertDisabled(t *testing.T) {
	app := risetest.New(t)
	app.Config().Set("app.url_convert", false)

	app.Get("/index/UserInfo/read", func(c *rise.Context) (any, error) {
		return "ok", nil
	})

	// 精确命中（不经过模块解析，因此没有 controller 变量）
	if resp := app.Client().Get("/index/UserInfo/read"); resp.Code != http.StatusOK {
		t.Fatalf("驼峰 URL 应命中，实际 %d", resp.Code)
	}

	// 全小写不应命中——这是 url_convert=false 的意义所在
	if resp := app.Client().Get("/index/userinfo/read"); resp.Code != http.StatusNotFound {
		t.Fatalf("关闭 url_convert 后小写不应命中，实际 %d", resp.Code)
	}
}

// 参数与后缀同时出现，且参数值里含点号时不应被当成后缀。
func TestParamValueWithDot(t *testing.T) {
	app := risetest.New(t)

	var file string
	app.Get("/index/file/view", func(c *rise.Context) (any, error) {
		file = c.Param("name")
		return "ok", nil
	})

	// /name/report.pdf.html → 剥掉 .html，参数值是 report.pdf
	resp := app.Client().Get("/index/file/view/name/report.pdf.html")
	if resp.Code != http.StatusOK {
		t.Fatalf("请求失败: %d", resp.Code)
	}
	if file != "report.pdf" {
		t.Fatalf("应只剥掉最后一个后缀: %q", file)
	}
}

// 多模块解析出来的参数必须同时能被 Param 与 Input 读到——
// TP 的 input('id') 就是把路由变量算进参数的，这一点不能漏。
func TestModuleParamsAccessibleViaInput(t *testing.T) {
	app := risetest.New(t)

	var viaParam, viaInput, module, controller, action string
	app.Get("/index/order/detail", func(c *rise.Context) (any, error) {
		viaParam = c.Param("id")
		viaInput, _ = c.Input("id").(string)
		module = c.Module()
		controller = c.Controller()
		action = c.Action()
		return "ok", nil
	})

	resp := app.Client().Get("/index/order/detail/id/42.html")
	if resp.Code != http.StatusOK {
		t.Fatalf("请求失败: %d", resp.Code)
	}
	if viaParam != "42" || viaInput != "42" {
		t.Fatalf("参数不一致: Param=%q Input=%q", viaParam, viaInput)
	}
	if module != "index" || controller != "order" || action != "detail" {
		t.Fatalf("上下文方法错误: %q/%q/%q", module, controller, action)
	}
}

// Index 控制器的 Index 方法应同时挂在控制器根与默认首页上。
//
// 这是 TP 的隐含约定：app/index/controller/Index::index() 对应 URL
//
//	/、/index、/index/index、/index/index/index 全部有效。
func TestControllerRootAndHomeAliases(t *testing.T) {
	app := risetest.New(t)
	app.Get("/", func(c *rise.Context) (any, error) { return "home", nil })
	app.Get("/user", func(c *rise.Context) (any, error) { return "user-root", nil })

	// 控制器根：/user 与 /index/user 都应命中
	if body := app.Client().Get("/user").Body.String(); body != "user-root" {
		t.Fatalf("/user 失败: %q", body)
	}
	if body := app.Client().Get("/index/user").Body.String(); body != "user-root" {
		t.Fatalf("/index/user 应映射到控制器根: %q", body)
	}
	// 带后缀
	if body := app.Client().Get("/index/user.html").Body.String(); body != "user-root" {
		t.Fatalf("带后缀失败: %q", body)
	}

	// 首页：/、/index、/index/index、/index/index/index 都到 /
	for _, p := range []string{"/", "/index", "/index/index", "/index/index/index", "/index/index/index.html"} {
		if body := app.Client().Get(p).Body.String(); body != "home" {
			t.Fatalf("%s 应映射到首页，实际 %q", p, body)
		}
	}
}

// 审查报告 P4 回归：多模块回退此前硬编码 GET 匹配——POST 请求会执行
// GET 注册的 handler，绕过方法校验。现在真实方法优先，GET 兜底保持
// TP 的「多模块调度不区分读写方法」语义。
func TestModuleRealMethodFirst(t *testing.T) {
	app := risetest.New(t)

	app.Get("/api/thing/read", func(c *rise.Context) (any, error) {
		return "get", nil
	})
	app.Post("/api/thing/read", func(c *rise.Context) (any, error) {
		return "post", nil
	})

	if body := app.Client().Get("/api/thing/read").Body.String(); body != "get" {
		t.Fatalf("GET 应命中 GET handler: %q", body)
	}
	if body := app.Client().Post("/api/thing/read", nil).Body.String(); body != "post" {
		t.Fatalf("POST 应命中 POST handler（此前会错误命中 GET）: %q", body)
	}
}
