package rise_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/risetest"
)

// 精确域名：只在该域名下命中，其他域名 404。
func TestDomainExact(t *testing.T) {
	app := risetest.New(t)

	app.Domain("admin.example.com", func(d *rise.Host) {
		d.Get("/user", func(c *rise.Context) (any, error) { return "admin-user", nil })
	})

	resp := app.Client().RequestWithHost(http.MethodGet, "admin.example.com", "/user")
	if resp.Code != http.StatusOK || resp.Body.String() != "admin-user" {
		t.Fatalf("精确域名未命中: %d %q", resp.Code, resp.Body.String())
	}

	// 其他域名访问同一路径应 404
	resp = app.Client().RequestWithHost(http.MethodGet, "other.com", "/user")
	if resp.Code != http.StatusNotFound {
		t.Fatalf("其他域名不应命中，实际 %d", resp.Code)
	}
}

// 域名优先于路径：同一路径在不同域名下分发到不同 handler。
func TestDomainIsolatesSamePath(t *testing.T) {
	app := risetest.New(t)

	app.Get("/api", func(c *rise.Context) (any, error) { return "default-api", nil })
	app.Domain("api.example.com", func(d *rise.Host) {
		d.Get("/api", func(c *rise.Context) (any, error) { return "domain-api", nil })
	})

	resp := app.Client().RequestWithHost(http.MethodGet, "api.example.com", "/api")
	if resp.Body.String() != "domain-api" {
		t.Fatalf("应命中域名组: %q", resp.Body.String())
	}

	resp = app.Client().RequestWithHost(http.MethodGet, "example.com", "/api")
	if resp.Body.String() != "default-api" {
		t.Fatalf("默认域名应命中全局路由: %q", resp.Body.String())
	}
}

// 域名组内不存在的路径不回退到默认组——这是刻意的严格语义。
func TestDomainNoFallback(t *testing.T) {
	app := risetest.New(t)

	app.Get("/only-default", func(c *rise.Context) (any, error) { return "default", nil })
	app.Domain("admin.example.com", func(d *rise.Host) {
		d.Get("/inside", func(c *rise.Context) (any, error) { return "inside", nil })
	})

	resp := app.Client().RequestWithHost(http.MethodGet, "admin.example.com", "/only-default")
	if resp.Code != http.StatusNotFound {
		t.Fatalf("域名组不应回退到默认组，实际 %d %q", resp.Code, resp.Body.String())
	}
}

// 泛三级：*.example.com 匹配 api.example.com，并注入 pan_domain。
func TestDomainWildcardSub(t *testing.T) {
	app := risetest.New(t)

	var pan string
	app.Domain("*.example.com", func(d *rise.Host) {
		d.Get("/home", func(c *rise.Context) (any, error) {
			pan = c.PanDomain()
			return "tenant-home", nil
		})
	})

	resp := app.Client().RequestWithHost(http.MethodGet, "api.example.com", "/home")
	if resp.Code != http.StatusOK {
		t.Fatalf("泛域名未命中: %d", resp.Code)
	}
	if pan != "api" {
		t.Fatalf("pan_domain 应为 api，实际 %q", pan)
	}

	// 另一层子域名
	resp = app.Client().RequestWithHost(http.MethodGet, "blog.example.com", "/home")
	if resp.Code != http.StatusOK || pan != "blog" {
		t.Fatalf("第二个子域名失败: %d %q", resp.Code, pan)
	}
}

// 泛三级只吃一层：*.example.com 不匹配 a.b.example.com。
func TestDomainWildcardSingleLevel(t *testing.T) {
	app := risetest.New(t)

	app.Domain("*.example.com", func(d *rise.Host) {
		d.Get("/home", func(c *rise.Context) (any, error) { return "ok", nil })
	})

	resp := app.Client().RequestWithHost(http.MethodGet, "a.b.example.com", "/home")
	if resp.Code != http.StatusNotFound {
		t.Fatalf("泛三级不应匹配两层子域，实际 %d", resp.Code)
	}
}

// 精确子域名优先于泛域名。
func TestDomainExactBeatsWildcard(t *testing.T) {
	app := risetest.New(t)

	app.Domain("*.example.com", func(d *rise.Host) {
		d.Get("/x", func(c *rise.Context) (any, error) { return "wildcard", nil })
	})
	app.Domain("admin.example.com", func(d *rise.Host) {
		d.Get("/x", func(c *rise.Context) (any, error) { return "exact", nil })
	})

	resp := app.Client().RequestWithHost(http.MethodGet, "admin.example.com", "/x")
	if resp.Body.String() != "exact" {
		t.Fatalf("精确域名应优先: %q", resp.Body.String())
	}

	resp = app.Client().RequestWithHost(http.MethodGet, "api.example.com", "/x")
	if resp.Body.String() != "wildcard" {
		t.Fatalf("其他子域名走泛域名: %q", resp.Body.String())
	}
}

// 泛二级 `*` 兜底，但 www 与裸域不参与（与 TP 一致——TP 的泛匹配
// 只在 subDomain 非空即 host ≥ 3 段时进行，审查 T2-D4 行为变更）。
func TestDomainCatchAll(t *testing.T) {
	app := risetest.New(t)

	app.Domain("*", func(d *rise.Host) {
		d.Get("/x", func(c *rise.Context) (any, error) {
			return "catchall:" + c.PanDomain(), nil
		})
	})

	// 3 段 host：命中，pan 为子域段
	resp := app.Client().RequestWithHost(http.MethodGet, "api.anything.com", "/x")
	if resp.Code != http.StatusOK {
		t.Fatalf("兜底域名未命中: %d", resp.Code)
	}
	if resp.Body.String() != "catchall:api" {
		t.Fatalf("pan_domain 错误: %q", resp.Body.String())
	}

	// www 不参与泛二级匹配
	resp = app.Client().RequestWithHost(http.MethodGet, "www.anything.com", "/x")
	if resp.Code != http.StatusNotFound {
		t.Fatalf("www 不应命中泛二级，实际 %d", resp.Code)
	}

	// 裸域（2 段）不参与泛二级匹配——TP 语义：subDomain 为空跳过泛匹配
	resp = app.Client().RequestWithHost(http.MethodGet, "anything.com", "/x")
	if resp.Code != http.StatusNotFound {
		t.Fatalf("裸域不应命中泛二级（TP 语义），实际 %d", resp.Code)
	}
}

// Host 带端口时仍应匹配（开发环境常见）。
func TestDomainIgnoresPort(t *testing.T) {
	app := risetest.New(t)

	app.Domain("admin.example.com", func(d *rise.Host) {
		d.Get("/x", func(c *rise.Context) (any, error) { return "ok", nil })
	})

	resp := app.Client().RequestWithHost(http.MethodGet, "admin.example.com:8000", "/x")
	if resp.Code != http.StatusOK {
		t.Fatalf("带端口的 Host 应匹配: %d", resp.Code)
	}
}

// 域名组内方法不符应 405，且不影响默认组。
func TestDomainMethodNotAllowed(t *testing.T) {
	app := risetest.New(t)

	app.Domain("api.example.com", func(d *rise.Host) {
		d.Post("/submit", func(c *rise.Context) (any, error) { return "posted", nil })
	})

	resp := app.Client().RequestWithHost(http.MethodGet, "api.example.com", "/submit")
	if resp.Code != http.StatusMethodNotAllowed {
		t.Fatalf("方法不符应 405，实际 %d", resp.Code)
	}
}

// 域名组内注册的中间件应生效。
func TestDomainMiddleware(t *testing.T) {
	app := risetest.New(t)

	app.Domain("admin.example.com", func(d *rise.Host) {
		d.Use(func(c *rise.Context, next rise.Next) error {
			return c.Text("blocked-by-mw").WriteTo(c.Writer)
		})
		d.Get("/x", func(c *rise.Context) (any, error) { return "should-not-reach", nil })
	})

	resp := app.Client().RequestWithHost(http.MethodGet, "admin.example.com", "/x")
	if resp.Body.String() != "blocked-by-mw" {
		t.Fatalf("域名组中间件未生效: %q", resp.Body.String())
	}
}

// 域名路由也应支持伪静态后缀与路径参数。
func TestDomainWithSuffixAndParams(t *testing.T) {
	app := risetest.New(t)

	var id string
	app.Domain("api.example.com", func(d *rise.Host) {
		d.Get("/item/:id", func(c *rise.Context) (any, error) {
			id = c.Param("id")
			return "ok", nil
		})
	})

	resp := app.Client().RequestWithHost(http.MethodGet, "api.example.com", "/item/7.html")
	if resp.Code != http.StatusOK {
		t.Fatalf("域名 + 后缀 + 参数失败: %d", resp.Code)
	}
	if id != "7" {
		t.Fatalf("参数未解析: %q", id)
	}
}

// 未注册任何域名时行为不变。
func TestNoDomainsNoEffect(t *testing.T) {
	app := risetest.New(t)
	app.Get("/x", func(c *rise.Context) (any, error) { return "ok", nil })

	resp := app.Client().RequestWithHost(http.MethodGet, "whatever.com", "/x")
	if resp.Code != http.StatusOK || resp.Body.String() != "ok" {
		t.Fatalf("无域名注册时应正常: %d %q", resp.Code, resp.Body.String())
	}
}

// DomainSuffix 支持短名注册。
func TestDomainSuffix(t *testing.T) {
	app := risetest.New(t)

	app.DomainSuffix("example.com")
	app.Domain("admin.example.com", func(d *rise.Host) {
		d.Get("/x", func(c *rise.Context) (any, error) { return "ok", nil })
	})

	resp := app.Client().RequestWithHost(http.MethodGet, "admin.example.com", "/x")
	if resp.Code != http.StatusOK {
		t.Fatalf("域名未命中: %d", resp.Code)
	}
}

// 域名路由必须能被 route:list 看到——否则排查「没生效」时会先怀疑注册。
func TestDomainRoutesListed(t *testing.T) {
	app := risetest.New(t)
	app.Get("/plain", func(c *rise.Context) (any, error) { return "ok", nil })
	app.Domain("api.example.com", func(d *rise.Host) {
		d.Get("/v1/items", func(c *rise.Context) (any, error) { return "ok", nil })
		d.Post("/v1/items", func(c *rise.Context) (any, error) { return "ok", nil })
	})

	names := app.App.DomainNames()
	if len(names) != 1 || names[0] != "api.example.com" {
		t.Fatalf("DomainNames 错误: %v", names)
	}

	entries := app.App.AllDomainRoutes()
	if len(entries) != 2 {
		t.Fatalf("应列出 2 条域名路由，实际 %d", len(entries))
	}
	if entries[0].Domain != "api.example.com" || entries[0].Path != "/v1/items" {
		t.Fatalf("条目内容错误: %+v", entries[0])
	}
}

// 注册顺序不影响匹配结果：先注册泛域名、后注册精确域名，
// 精确域名仍应优先。
func TestDomainOrderIndependent(t *testing.T) {
	app := risetest.New(t)

	app.Domain("*.example.com", func(d *rise.Host) {
		d.Get("/x", func(c *rise.Context) (any, error) { return "wild", nil })
	})
	app.Domain("api.example.com", func(d *rise.Host) {
		d.Get("/x", func(c *rise.Context) (any, error) { return "exact", nil })
	})

	resp := app.Client().RequestWithHost(http.MethodGet, "api.example.com", "/x")
	if resp.Body.String() != "exact" {
		t.Fatalf("精确域名应优先，与注册顺序无关: %q", resp.Body.String())
	}
}

// ── T2 HTTP 核心回归（审查 T2-C3/C4）────────────────────────────────

// C4 回归：域名组内重复注册原地更新，不得产生幻影记录。
func TestDomainDuplicateRegistrationNoPhantom(t *testing.T) {
	app := risetest.New(t)
	h := func(c *rise.Context) (any, error) { return "second", nil }
	app.Domain("api.example.com", func(d *rise.Host) {
		d.Get("/user", func(c *rise.Context) (any, error) { return "first", nil })
		d.Get("/user", h)
	})
	if n := len(app.DomainRoutes("api.example.com")); n != 1 {
		t.Fatalf("重复注册后应只有 1 条记录，实际 %d（幻影路由）", n)
	}
	resp := app.Client().RequestWithHost(http.MethodGet, "api.example.com", "/user")
	if resp.Body.String() != "second" {
		t.Fatalf("后注册者应生效: %q", resp.Body.String())
	}
}

// C3 回归：域名路由的 Route 元数据方法给出明确 panic，而非 index 崩溃。
func TestDomainRouteMetadataPanicsClearly(t *testing.T) {
	app := risetest.New(t)
	app.Domain("api.example.com", func(d *rise.Host) {
		d.Get("/user", func(c *rise.Context) (any, error) { return "u", nil })
	})

	// 重新构造拿 Route 句柄：Domain 注册闭包里拿不到返回值，
	// 用单独的 Host 注册获取
	var r *rise.Route
	app.Domain("api2.example.com", func(d *rise.Host) {
		r = d.Get("/user", func(c *rise.Context) (any, error) { return "u", nil })
	})

	func() {
		defer func() {
			if rec := recover(); rec == nil {
				t.Fatal("域名路由 Name() 应 panic")
			} else if !strings.Contains(fmt.Sprint(rec), "域名路由") {
				t.Fatalf("panic 应给出明确说明，实际 %v", rec)
			}
		}()
		r.Name("x")
	}()
	func() {
		defer func() {
			if rec := recover(); rec == nil {
				t.Fatal("域名路由 Path() 应 panic")
			}
		}()
		r.Path()
	}()
	func() {
		defer func() {
			if rec := recover(); rec == nil {
				t.Fatal("域名路由 Method() 应 panic")
			}
		}()
		r.Method()
	}()
}

// 4 段 host 下泛二级的 pan 与 www 判定按 TP 口径
// （Route::checkDomain：pan = subDomain 末段 = host 倒数第二段）。
func TestDomainCatchAllFourLabels(t *testing.T) {
	app := risetest.New(t)

	app.Domain("*", func(d *rise.Host) {
		d.Get("/x", func(c *rise.Context) (any, error) {
			return "catchall:" + c.PanDomain(), nil
		})
	})

	// a.b.example.com：pan 取 subDomain 末段 b（TP 语义），不再是 a
	resp := app.Client().RequestWithHost(http.MethodGet, "a.b.example.com", "/x")
	if resp.Code != http.StatusOK || resp.Body.String() != "catchall:b" {
		t.Fatalf("4 段 host 的 pan 应为倒数第二段 b: %d %q", resp.Code, resp.Body.String())
	}

	// 倒数第二段是 www：整体跳过泛二级（TP 把 www 结尾子域与裸域等价）
	resp = app.Client().RequestWithHost(http.MethodGet, "a.www.example.com", "/x")
	if resp.Code != http.StatusNotFound {
		t.Fatalf("倒数第二段为 www 不应命中泛二级（TP 语义），实际 %d", resp.Code)
	}

	// 前缀是 www 但倒数第二段不是：照常命中
	resp = app.Client().RequestWithHost(http.MethodGet, "www.b.example.com", "/x")
	if resp.Code != http.StatusOK || resp.Body.String() != "catchall:b" {
		t.Fatalf("www 前缀 + b 后缀应命中且 pan=b: %d %q", resp.Code, resp.Body.String())
	}
}
