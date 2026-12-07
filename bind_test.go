package rise_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/risetest"
)

// blog 控制器：覆盖动作的各种命名形态。
type blog struct{ hits []string }

func (b *blog) Read(c *rise.Context) (any, error) {
	b.hits = append(b.hits, "read")
	return "read:" + c.Param("id"), nil
}

func (b *blog) GetList(c *rise.Context) (any, error) {
	return "list", nil
}

func (b *blog) PostSave(c *rise.Context) (any, error) {
	return "saved", nil
}

func (b *blog) Get(c *rise.Context) (any, error) {
	return "root", nil
}

func (b *blog) UserInfo(c *rise.Context) (any, error) {
	return "info", nil
}

func (b *blog) String() string { return "blog" } // 辅助方法，不应被注册

// firstRead 与 secondRead 用于同名动作、不同前缀的命名测试。
type firstRead struct{}

func (firstRead) Read(c *rise.Context) (any, error) { return "first", nil }

type secondRead struct{}

func (secondRead) Read(c *rise.Context) (any, error) { return "second", nil }

// badSig 带动作形态但签名不对。
type badSig struct{}

func (badSig) Handle(c *rise.Context) {}

// Bind 基本行为：路径生成、动词前缀、snake_case、辅助方法跳过。
func TestBindRoutes(t *testing.T) {
	app := risetest.New(t)
	app.Bind("/blog", &blog{})

	want := map[string]bool{
		"* /blog/read":      false,
		"GET /blog/list":    false,
		"POST /blog/save":   false,
		"GET /blog":         false,
		"* /blog/user_info": false,
	}
	for _, r := range app.Routes() {
		key := r.Method + " " + r.Path
		if _, ok := want[key]; ok {
			want[key] = true
		}
		if strings.HasSuffix(r.Path, "/string") {
			t.Fatal("辅助方法 String 不应被注册为路由")
		}
	}
	for k, found := range want {
		if !found {
			t.Errorf("缺少路由 %s；实际: %v", k, app.Routes())
		}
	}
}

// 实际请求走通绑定路由与动词限制。
func TestBindServe(t *testing.T) {
	app := risetest.New(t)
	b := &blog{}
	app.Bind("/blog", b)

	// 绑定动作是静态路径（TP 语义）；动态段仍用 app.Get 显式注册
	r := app.Client().Get("/blog/read")
	if r.Code != 200 {
		t.Fatalf("绑定路由应 200，得到 %d: %s", r.Code, r.Body.String())
	}
	if r.Body.String() != "read:" {
		t.Fatalf("动作应被执行: %q", r.Body.String())
	}

	// 动词限制：POST 打在 GetList 上不应 200
	r2 := app.Client().Post("/blog/list", nil)
	if r2.Code == 200 {
		t.Fatal("GET 限定的动作不应响应 POST")
	}
}

// 自动命名与 app.URL 反查。
func TestBindNames(t *testing.T) {
	app := risetest.New(t)
	app.Bind("/blog", &blog{})

	// 绑定路由是静态路径，多余参数进查询串
	if u := app.URL("blog.read", map[string]any{"id": 7}); u != "/blog/read?id=7" {
		t.Fatalf("URL 反查 blog.read 应为 /blog/read?id=7，得到 %q", u)
	}
	if u := app.URL("blog.list"); u != "/blog/list" {
		t.Fatalf("URL 反查 blog.list 应为 /blog/list，得到 %q", u)
	}
}

// 裸动词方法挂在前缀根路径。
func TestBindVerbRoot(t *testing.T) {
	app := risetest.New(t)
	app.Bind("/blog", &blog{})

	if r := app.Client().Get("/blog"); r.Body.String() != "root" {
		t.Fatalf("裸 Get 应挂前缀根: %q (%d)", r.Body.String(), r.Code)
	}
}

// 非控制器类型启动期 panic。
func TestBindRejectsNonStruct(t *testing.T) {
	app := risetest.New(t)
	defer func() {
		if recover() == nil {
			t.Fatal("非结构体应 panic")
		}
	}()
	app.Bind("/x", "not a controller")
}

// 签名不符但带 *Context 的方法启动期 panic。
func TestBindRejectsBadSignature(t *testing.T) {
	app := risetest.New(t)
	defer func() {
		msg := fmt.Sprint(recover())
		if !strings.Contains(msg, "签名必须是") {
			t.Fatalf("panic 信息应说明签名要求: %q", msg)
		}
	}()
	app.Bind("/x", &badSig{})
}

// 值传递（非指针）直接 panic 提示——值方法集拿不到指针接收者动作，
// 用户会莫名少路由。
func TestBindRejectsValue(t *testing.T) {
	app := risetest.New(t)
	defer func() {
		if recover() == nil {
			t.Fatal("传值应 panic 提示")
		}
	}()
	app.Bind("/x", blog{})
}

// 不同前缀的同名动作各自命名，互不冲突。
func TestBindSameActionDifferentPrefix(t *testing.T) {
	app := risetest.New(t)
	app.Bind("/first", &firstRead{})
	app.Bind("/second", &secondRead{})

	if u := app.URL("first.read"); u != "/first/read" {
		t.Fatalf("first.read 应指向 /first/read: %q", u)
	}
	if u := app.URL("second.read"); u != "/second/read" {
		t.Fatalf("second.read 应指向 /second/read: %q", u)
	}
}

// 同前缀重复绑定时，先注册的自动命名保留（不覆盖）。
func TestBindNameCollisionKeepsFirst(t *testing.T) {
	app := risetest.New(t)
	app.Bind("/first", &firstRead{})
	app.Bind("/first", &secondRead{}) // 两条路由都注册，但名字只留先来的

	if u := app.URL("first.read"); u != "/first/read" {
		t.Fatalf("first.read 应指向先注册的 /first/read: %q", u)
	}
	if r := app.Client().Get("/first/read"); r.Body.String() != "second" {
		t.Fatalf("后绑定应覆盖处理器: %q", r.Body.String())
	}
}

// ── 撞名 fail-fast（与 Resource/Y8 对齐）────────────────────────────

// 同路径动词配对：GetUserInfo + PostUserInfo 共用 blog.user_info 是合法用法。
type pairedVerbs struct{}

func (pairedVerbs) GetUserInfo(c *rise.Context) (any, error)  { return "get", nil }
func (pairedVerbs) PostUserInfo(c *rise.Context) (any, error) { return "post", nil }

func TestBindVerbPairingSharesName(t *testing.T) {
	app := risetest.New(t)
	app.Bind("/api", &pairedVerbs{}) // 不应 panic

	if u := app.URL("api.user_info"); u != "/api/user_info" {
		t.Fatalf("动词配对应共用名字: %q", u)
	}
	if r := app.Client().Get("/api/user_info"); r.Body.String() != "get" {
		t.Fatalf("GET 路径应注册: %q", r.Body.String())
	}
	if r := app.Client().Post("/api/user_info", nil); r.Body.String() != "post" {
		t.Fatalf("POST 路径应注册: %q", r.Body.String())
	}
}

// 跨控制器/手写路由的命名冲突：装配期 panic，不再静默跳过。
type blogReader struct{}

func (blogReader) Read(c *rise.Context) (any, error) { return "bound", nil }

func TestBindNameCollisionPanics(t *testing.T) {
	app := risetest.New(t)
	app.Get("/other/read", func(c *rise.Context) (any, error) { return nil, nil }).Name("blog.read")

	defer func() {
		if r := recover(); r == nil {
			t.Fatal("跨路径命名冲突应 panic")
		} else if !strings.Contains(fmt.Sprint(r), "blog.read") {
			t.Fatalf("panic 信息应含冲突名字: %v", r)
		}
	}()
	app.Bind("/blog", &blogReader{})
}
