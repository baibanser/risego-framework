package rise_test

// 响应收尾钩子（OnResponseFlush，v0.4 正式化）的行为契约：
// FIFO 注册序、最终错误透传、Context 池化复用后不残留。

import (
	"fmt"
	"testing"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/risetest"
)

// TestOnResponseFlushOrderAndErr 验证：钩子按注册序（FIFO）执行，
// 收到的 err 是整个请求的最终错误（handler 返回的错误要能透传）。
func TestOnResponseFlushOrderAndErr(t *testing.T) {
	app := risetest.New(t)

	var order []string
	app.Use(func(c *rise.Context, next rise.Next) error {
		err := next()
		// 外层中间件在 next() 之后注册——内层（handler）先注册、先收尾
		c.OnResponseFlushFunc(func(err error) {
			order = append(order, fmt.Sprintf("outer:%v", err))
		})
		return err
	})
	app.Get("/boom", func(c *rise.Context) (any, error) {
		c.OnResponseFlushFunc(func(err error) {
			order = append(order, fmt.Sprintf("handler:%v", err))
		})
		return nil, rise.Abort(400, "boom")
	})

	w := app.Client().Get("/boom")
	app.Client().AssertStatus(w, 400)

	if len(order) != 2 {
		t.Fatalf("应收 2 次钩子, got %v", order)
	}
	if order[0] != "handler:boom" {
		t.Fatalf("第一个钩子应是 handler 且拿到最终错误: %q", order[0])
	}
	if order[1] != "outer:boom" {
		t.Fatalf("第二个钩子应是外层中间件且拿到同一错误: %q", order[1])
	}
}

// TestOnResponseFlushSuccessNil 验证成功路径：err 为 nil，钩子仍执行。
func TestOnResponseFlushSuccessNil(t *testing.T) {
	app := risetest.New(t)

	var gotErr error
	called := false
	app.Get("/ok", func(c *rise.Context) (any, error) {
		c.OnResponseFlushFunc(func(err error) {
			called = true
			gotErr = err
		})
		return "ok", nil
	})

	w := app.Client().Get("/ok")
	app.Client().AssertStatus(w, 200)
	if !called {
		t.Fatal("成功路径钩子也应执行")
	}
	if gotErr != nil {
		t.Fatalf("成功路径 err 应为 nil, got %v", gotErr)
	}
}

// TestOnResponseFlushNotLeakedAcrossRequests 验证 Context 池化复用不残留：
// 第一个请求注册的钩子不能在第二个请求里被再次触发。
func TestOnResponseFlushNotLeakedAcrossRequests(t *testing.T) {
	app := risetest.New(t)

	calls := 0
	app.Get("/with", func(c *rise.Context) (any, error) {
		c.OnResponseFlushFunc(func(err error) { calls++ })
		return "with", nil
	})
	app.Get("/clean", func(c *rise.Context) (any, error) { return "clean", nil })

	app.Client().Get("/with")
	app.Client().Get("/clean")

	if calls != 1 {
		t.Fatalf("钩子应只触发 1 次（不能跨请求残留）, got %d", calls)
	}
}

// TestWithResponseFlusherDeprecatedStillWorks 验证弃用的旧入口仍可用
// （转发到 OnResponseFlush），给存量用户一个版本的迁移窗口。
func TestWithResponseFlusherDeprecatedStillWorks(t *testing.T) {
	app := risetest.New(t)

	fired := false
	app.Get("/legacy", func(c *rise.Context) (any, error) {
		// 有意使用弃用入口：本测试守住它的转发行为
		rise.WithResponseFlusher(c, responseFlusherStub{fn: func(err error) {
			fired = true
		}})
		return "legacy", nil
	})

	app.Client().Get("/legacy")
	if !fired {
		t.Fatal("弃用入口应转发并触发钩子")
	}
}

// TestOnResponseFlushInterface 用接口形态注册（trace/reqcache 的用法），
// 验证非函数载体的 ResponseFlusher 同样工作。
func TestOnResponseFlushInterface(t *testing.T) {
	app := risetest.New(t)

	var msg string
	app.Get("/iface", func(c *rise.Context) (any, error) {
		c.OnResponseFlush(responseFlusherStub{fn: func(err error) { msg = "flushed" }})
		return "iface", nil
	})

	app.Client().Get("/iface")
	if msg != "flushed" {
		t.Fatalf("接口形态钩子未执行, msg=%q", msg)
	}
}

// responseFlusherStub 是测试用的最小 ResponseFlusher 实现。
type responseFlusherStub struct {
	fn func(err error)
}

func (s responseFlusherStub) FlushResponse(err error) { s.fn(err) }
