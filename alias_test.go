package rise_test

import (
	"testing"

	"github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/risetest"
)

func newAliasApp(t *testing.T) *risetest.App {
	t.Helper()
	app := risetest.New(t)
	app.Get("/posts/:id", func(c *rise.Context) (any, error) {
		return "post:" + c.Param("id"), nil
	})
	app.Post("/posts", func(c *rise.Context) (any, error) {
		return "created", nil
	})
	return app
}

// 基本别名：GET 与 POST 都跟随。
func TestAliasAllMethods(t *testing.T) {
	app := newAliasApp(t)
	app.Alias("/articles", "/posts")
	app.Alias("/articles/:id", "/posts/:id")

	if r := app.Client().Get("/articles/42"); r.Body.String() != "post:42" {
		t.Fatalf("GET 别名应命中: %q (%d)", r.Body.String(), r.Code)
	}
	if r := app.Client().Post("/articles", nil); r.Body.String() != "created" {
		t.Fatalf("POST 别名应命中: %q (%d)", r.Body.String(), r.Code)
	}
}

// 别名指向别名（链式）；别名是精确路径匹配，参数段要逐条注册。
func TestAliasChain(t *testing.T) {
	app := newAliasApp(t)
	app.Alias("/a", "/posts")
	app.Alias("/a/:id", "/posts/:id")
	app.Alias("/b", "/a")
	app.Alias("/b/:id", "/a/:id")
	app.Alias("/c", "/b")
	app.Alias("/c/:id", "/b/:id")

	if r := app.Client().Get("/c/1"); r.Body.String() != "post:1" {
		t.Fatalf("链式别名应解析到目标: %q", r.Body.String())
	}
	if r := app.Client().Get("/b"); r.Code == 200 {
		t.Fatalf("/b 已别名但目标 /a 无路由，应 404: %d", r.Code)
	}
}

// 别名注册晚于路由注册也生效；先起别名后注册路由同样生效。
func TestAliasOrderIndependent(t *testing.T) {
	app := newAliasApp(t)
	app.Alias("/late", "/posts/1") // 无此路由，先存着

	app.Get("/posts/1", func(c *rise.Context) (any, error) {
		return "one", nil
	})
	if r := app.Client().Get("/late"); r.Body.String() != "one" {
		t.Fatalf("先别名后路由应生效: %q (%d)", r.Body.String(), r.Code)
	}
}

// 未注册目标照常 404，别名不做存在性校验。
func TestAliasTargetMissing(t *testing.T) {
	app := newAliasApp(t)
	app.Alias("/ghost", "/nowhere")

	if r := app.Client().Get("/ghost"); r.Code == 200 {
		t.Fatal("目标路由未注册应 404")
	}
}

// 别名成环启动期 panic。
func TestAliasCyclePanics(t *testing.T) {
	app := newAliasApp(t)
	app.Alias("/a", "/b")
	defer func() {
		if recover() == nil {
			t.Fatal("别名成环应 panic")
		}
	}()
	app.Alias("/b", "/a")
}

// 自指向 panic。
func TestAliasSelfPanics(t *testing.T) {
	app := newAliasApp(t)
	defer func() {
		if recover() == nil {
			t.Fatal("自指向应 panic")
		}
	}()
	app.Alias("/same", "/same")
}
