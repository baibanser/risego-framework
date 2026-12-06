package rise_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/risetest"
)

// echo 返回一个固定标签的 handler，用于区分命中了哪条路由。
func echo(label string) rise.Handler {
	return func(c *rise.Context) (any, error) { return label, nil }
}

// 七条标准动作全部注册且各自命中。
func TestResourceAllActions(t *testing.T) {
	app := risetest.New(t)
	app.Resource("/blog", rise.Resource{
		Index:   echo("index"),
		Create:  echo("create"),
		Save:    echo("save"),
		Read:    echo("read"),
		Edit:    echo("edit"),
		Update:  echo("update"),
		Destroy: echo("destroy"),
	})

	cases := []struct {
		method, path, want string
	}{
		{http.MethodGet, "/blog", "index"},
		{http.MethodGet, "/blog/create", "create"},
		{http.MethodPost, "/blog", "save"},
		{http.MethodGet, "/blog/7", "read"},
		{http.MethodGet, "/blog/7/edit", "edit"},
		{http.MethodPut, "/blog/7", "update"},
		{http.MethodDelete, "/blog/7", "destroy"},
	}

	for _, c := range cases {
		resp := app.Client().Request(c.method, c.path)
		if resp.Code != http.StatusOK {
			t.Fatalf("%s %s 应 200，实际 %d", c.method, c.path, resp.Code)
		}
		if got := resp.Body.String(); got != c.want {
			t.Fatalf("%s %s 应命中 %q，实际 %q", c.method, c.path, c.want, got)
		}
	}
}

// 路径参数 :id 应正确解析。
func TestResourceParam(t *testing.T) {
	app := risetest.New(t)
	var got string
	app.Resource("/post", rise.Resource{
		Read: func(c *rise.Context) (any, error) {
			got = c.Param("id")
			return "ok", nil
		},
	})

	app.Client().Get("/post/42")
	if got != "42" {
		t.Fatalf("id 应为 42，实际 %q", got)
	}
}

// 为 nil 的动作不注册，访问时 404。
func TestResourceNilActionsSkipped(t *testing.T) {
	app := risetest.New(t)
	app.Resource("/readonly", rise.Resource{
		Index: echo("index"),
		Read:  echo("read"),
	})

	if resp := app.Client().Get("/readonly"); resp.Body.String() != "index" {
		t.Fatalf("index 应可用")
	}
	if resp := app.Client().Get("/readonly/1"); resp.Body.String() != "read" {
		t.Fatalf("read 应可用")
	}

	// 未提供的动作：路径存在（GET 已注册）但方法没注册 → 405 而不是 404。
	// 这才是正确语义——404 会让客户端以为资源不存在，
	// 405 才准确表达「这个资源不支持该动作」。
	if resp := app.Client().Request(http.MethodDelete, "/readonly/1"); resp.Code != http.StatusMethodNotAllowed {
		t.Fatalf("destroy 未提供应 405，实际 %d", resp.Code)
	}
	// 注意 /readonly/create 会命中 read，id="create"——因为路径确实存在
	// 一条 GET 路由（:id）。这与 TP 一致：一旦注册了 :id，静态段会被它吃掉。
	// 想避免这种情况，就别注册 :id，或者给静态路径单独注册。
	if resp := app.Client().Get("/readonly/create"); resp.Body.String() != "read" {
		t.Fatalf("create 应落到 read（id=create），实际 %q", resp.Body.String())
	}
}

// 命名路由：资源名取路径最后一段。
func TestResourceNaming(t *testing.T) {
	app := risetest.New(t)
	app.Resource("/admin/post", rise.Resource{
		Index:  echo("index"),
		Read:   echo("read"),
		Update: echo("update"),
	})

	if got := app.URL("post.index"); got != "/admin/post" {
		t.Fatalf("post.index 应为 /admin/post，实际 %q", got)
	}
	if got := app.URL("post.read", map[string]any{"id": 1}); got != "/admin/post/1" {
		t.Fatalf("post.read 应为 /admin/post/1，实际 %q", got)
	}
	if got := app.URL("post.update", map[string]any{"id": 1}); got != "/admin/post/1" {
		t.Fatalf("post.update 应为 /admin/post/1，实际 %q", got)
	}
}

// 带尾斜杠的 path 不应产生双斜杠。
func TestResourceTrailingSlash(t *testing.T) {
	app := risetest.New(t)
	app.Resource("/blog/", rise.Resource{Index: echo("index")})

	resp := app.Client().Get("/blog")
	if resp.Code != http.StatusOK || resp.Body.String() != "index" {
		t.Fatalf("尾斜杠应被规整，实际 %d %q", resp.Code, resp.Body.String())
	}
}

// ResourceOnly 只注册指定动作。
func TestResourceOnly(t *testing.T) {
	app := risetest.New(t)
	app.ResourceOnly("/item", rise.Resource{
		Index:   echo("index"),
		Read:    echo("read"),
		Destroy: echo("destroy"),
	}, "index", "read")

	if resp := app.Client().Get("/item"); resp.Body.String() != "index" {
		t.Fatal("index 应注册")
	}
	if resp := app.Client().Get("/item/1"); resp.Body.String() != "read" {
		t.Fatal("read 应注册")
	}
	// read 已注册，因此 DELETE 是 405（方法不允许），不是 404
	if resp := app.Client().Request(http.MethodDelete, "/item/1"); resp.Code != http.StatusMethodNotAllowed {
		t.Fatalf("destroy 不应注册，应 405，实际 %d", resp.Code)
	}
}

// ResourceExcept 排除指定动作。
func TestResourceExcept(t *testing.T) {
	app := risetest.New(t)
	app.ResourceExcept("/item", rise.Resource{
		Index:   echo("index"),
		Read:    echo("read"),
		Destroy: echo("destroy"),
	}, "destroy")

	if resp := app.Client().Get("/item"); resp.Body.String() != "index" {
		t.Fatal("index 应注册")
	}
	if resp := app.Client().Request(http.MethodDelete, "/item/1"); resp.Code != http.StatusMethodNotAllowed {
		t.Fatalf("destroy 应被排除，应 405，实际 %d", resp.Code)
	}
}

// 未知动作名在启动期 panic，而不是静默忽略。
func TestResourceOnlyUnknownAction(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("未知动作名应 panic")
		}
	}()

	app := rise.New()
	app.ResourceOnly("/x", rise.Resource{Index: echo("i")}, "list")
}

// 方法不符时 405（不是 404）。
func TestResourceMethodNotAllowed(t *testing.T) {
	app := risetest.New(t)
	app.Resource("/blog", rise.Resource{Index: echo("index")})

	// POST /blog 没注册（Save 为 nil）→ 但 GET 存在，应 405
	resp := app.Client().Request(http.MethodPost, "/blog")
	if resp.Code != http.StatusMethodNotAllowed {
		t.Fatalf("应 405，实际 %d", resp.Code)
	}
}

// 资源路由出现在 route:list 里。
func TestResourceInRoutes(t *testing.T) {
	app := risetest.New(t)
	app.Resource("/blog", rise.Resource{
		Index: echo("index"),
		Read:  echo("read"),
	})

	var paths []string
	for _, r := range app.App.Routes() {
		paths = append(paths, r.Path)
	}
	joined := strings.Join(paths, ",")
	if !strings.Contains(joined, "/blog") || !strings.Contains(joined, "/blog/:id") {
		t.Fatalf("路由列表应包含资源路由，实际: %s", joined)
	}
}
