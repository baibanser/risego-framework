package rise_test

import (
	"errors"
	"testing"

	"github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/event"
	"github.com/baibanser/risego-framework/lang"
	"github.com/baibanser/risego-framework/risetest"
)

// app_begin 事件必须在路由匹配后、handler 执行前触发。
func TestAppBeginEvent(t *testing.T) {
	app := risetest.New(t)

	var order []string
	app.Events().Listen(event.AppBegin, func(e *event.Event) error {
		order = append(order, "event")
		return nil
	}, event.Priority(10))

	app.Get("/x", func(c *rise.Context) (any, error) {
		order = append(order, "handler")
		return "ok", nil
	})

	app.Client().Get("/x")

	if len(order) != 2 || order[0] != "event" || order[1] != "handler" {
		t.Fatalf("执行顺序应为 event → handler，实际 %v", order)
	}
}

// 监听器返回错误时，不应执行 handler。
func TestAppBeginEventErrorBlocksHandler(t *testing.T) {
	app := risetest.New(t)

	app.Events().Listen(event.AppBegin, func(e *event.Event) error {
		return errors.New("拦截")
	})

	handlerCalled := false
	app.Get("/x", func(c *rise.Context) (any, error) {
		handlerCalled = true
		return "ok", nil
	})

	app.Client().Get("/x")

	if handlerCalled {
		t.Fatal("app_begin 返回错误时不应执行 handler")
	}
}

// 没有监听器时不该有任何行为变化。
func TestNoListenersNoEffect(t *testing.T) {
	app := risetest.New(t)
	app.Get("/x", func(c *rise.Context) (any, error) { return "ok", nil })

	resp := app.Client().Get("/x")
	if resp.Code != 200 || resp.Body.String() != "ok" {
		t.Fatalf("无监听器时响应异常: %d %q", resp.Code, resp.Body.String())
	}
}

// Accept-Language 应能切换文案，且不污染应用级默认语言。
func TestContextLangNegotiation(t *testing.T) {
	app := risetest.New(t)

	tr := app.Lang()
	if err := tr.LoadYAML("zh-cn", []byte("greet: 你好\n")); err != nil {
		t.Fatal(err)
	}
	if err := tr.LoadYAML("en", []byte("greet: Hello\n")); err != nil {
		t.Fatal(err)
	}
	tr.SetLocale("zh-cn")

	app.Get("/greet", func(c *rise.Context) (any, error) {
		return c.T("greet"), nil
	})

	// 默认中文
	if body := app.Client().Get("/greet").Body.String(); body != "你好" {
		t.Fatalf("默认语言错误: %q", body)
	}

	// Accept-Language: en
	resp := app.Client().RequestWith("GET", "/greet", map[string]string{
		"Accept-Language": "en-US,en;q=0.9",
	})
	if body := resp.Body.String(); body != "Hello" {
		t.Fatalf("语言协商失败: %q", body)
	}

	// 应用级默认语言不受影响
	if got := app.Lang().Get("greet"); got != "你好" {
		t.Fatalf("协商污染了默认语言: %q", got)
	}
}

// 占位符替换要走通整条链路（模板/控制器都能用）。
func TestContextLangPlaceholder(t *testing.T) {
	app := risetest.New(t)
	if err := app.Lang().LoadYAML("zh-cn", []byte("welcome: 你好，{name}\n")); err != nil {
		t.Fatal(err)
	}

	app.Get("/w", func(c *rise.Context) (any, error) {
		return c.T("welcome", map[string]any{"name": "张三"}), nil
	})

	if body := app.Client().Get("/w").Body.String(); body != "你好，张三" {
		t.Fatalf("占位符替换失败: %q", body)
	}

	_ = lang.Default() // 确保包级 API 可用
}
