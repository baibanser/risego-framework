package rise_test

import (
	"net/http"
	"strings"
	"testing"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/risetest"
)

// 中间件自己写响应后调用 Abort()，框架不应再输出一次。
//
// 不调用 Abort 的话，ServeHTTP 会再走一次 Negotiate + WriteTo，
// net/http 报 "superfluous WriteHeader"——页面看着正常，日志刷满错误。
func TestMiddlewareAbort(t *testing.T) {
	a := risetest.New(t)

	a.Use(func(c *rise.Context, next rise.Next) error {
		if c.URL.Path == "/blocked" {
			if err := c.Redirect("/login").WriteTo(c.Writer); err != nil {
				return err
			}
			return c.Abort()
		}
		return next()
	})

	reached := false
	a.Get("/blocked", func(c *rise.Context) (any, error) {
		reached = true
		return "不该执行到这里", nil
	})
	a.Get("/ok", func(c *rise.Context) (any, error) {
		return "ok", nil
	})

	w := a.Client().Get("/blocked")
	if w.Code != http.StatusFound {
		t.Fatalf("状态码应为 302，实际 %d", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/login" {
		t.Fatalf("Location 应为 /login，实际 %q", loc)
	}
	if reached {
		t.Fatal("Abort 之后 handler 不该执行")
	}
	if strings.Contains(w.Body.String(), "不该执行到这里") {
		t.Fatalf("响应体不该包含 handler 的输出: %q", w.Body.String())
	}
	// 只应有一次状态码写入
	if w.Code != http.StatusFound {
		t.Fatalf("响应被写了两次（状态码被覆盖）: %d", w.Code)
	}

	// 未命中的路径仍正常走完中间件链
	if got := a.Client().Get("/ok").Body.String(); got != "ok" {
		t.Fatalf("/ok 应为 ok，实际 %q", got)
	}
}

// handler 返回 nil, nil 视为「响应已自行处理」，不输出空响应。
func TestHandlerNilSkipsOutput(t *testing.T) {
	a := risetest.New(t)

	a.Get("/raw", func(c *rise.Context) (any, error) {
		c.Writer.Header().Set("X-Custom", "1")
		_, err := c.Writer.Write([]byte("手写内容"))
		return nil, err
	})

	w := a.Client().Get("/raw")
	if w.Body.String() != "手写内容" {
		t.Fatalf("响应体被覆盖: %q", w.Body.String())
	}
	if w.Header().Get("X-Custom") != "1" {
		t.Fatal("响应头丢失")
	}
}
