// Package risetest 提供隔离的测试应用与请求客户端。
//
//	a := risetest.New(t)
//	a.Get("/ping", func(c *rise.Context) (any, error) { return "pong", nil })
//
//	w := a.Client().Get("/ping")
//	a.Client().AssertStatus(w, 200)
//
// 注册用 a.Get/a.Post（来自 rise.App），发请求用 a.Client()，
// 两套语义分开，避免方法名互相遮蔽。
package risetest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/config"
	"github.com/baibanser/risego-framework/exception"
	"github.com/baibanser/risego-framework/log"
)

// App 是测试用的应用包装，路由注册直接沿用 rise.App 的方法。
type App struct {
	*rise.App
	t      *testing.T
	client *Client
}

// New 创建一个隔离的测试应用（独立配置、独立容器、静默日志）。
func New(t *testing.T) *App {
	t.Helper()

	a := rise.New().
		SetDebug(true).
		SetConfig(config.New()).
		SetLogger(log.New(log.Options{Level: log.LevelError, Out: io.Discard}))
	a.SetErrorRenderer(&exception.Renderer{Debug: true})

	prev := rise.Default()
	rise.SetDefault(a)
	t.Cleanup(func() { rise.SetDefault(prev) })

	ta := &App{App: a, t: t}
	ta.client = &Client{app: ta, t: t}
	return ta
}

// Client 返回请求客户端。
func (a *App) Client() *Client { return a.client }

// Client 发起请求并断言。
type Client struct {
	app *App
	t   *testing.T
}

// Request 发起请求。
func (c *Client) Request(method, path string, body ...io.Reader) *httptest.ResponseRecorder {
	c.t.Helper()

	var r io.Reader
	if len(body) > 0 {
		r = body[0]
	}

	req := httptest.NewRequest(method, path, r)
	if r != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	w := httptest.NewRecorder()
	c.app.ServeHTTP(w, req)
	return w
}

// RequestWith 发起带请求头的请求。
func (c *Client) RequestWith(method, path string, headers map[string]string) *httptest.ResponseRecorder {
	c.t.Helper()

	req := httptest.NewRequest(method, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	c.app.ServeHTTP(w, req)
	return w
}

// RequestWithHost 发起指定 Host 的请求（域名路由测试用）。
//
// httptest.NewRequest 默认把 Host 设为 example.com，测域名路由时不够用。
// host 可以带端口，用来验证「端口不影响域名匹配」。
func (c *Client) RequestWithHost(method, host, path string) *httptest.ResponseRecorder {
	c.t.Helper()

	req := httptest.NewRequest(method, path, nil)
	req.Host = host
	w := httptest.NewRecorder()
	c.app.ServeHTTP(w, req)
	return w
}

// Get 发起 GET 请求。
func (c *Client) Get(path string) *httptest.ResponseRecorder {
	c.t.Helper()
	return c.Request(http.MethodGet, path)
}

// Post 发起 POST 请求。
func (c *Client) Post(path string, body io.Reader) *httptest.ResponseRecorder {
	c.t.Helper()
	return c.Request(http.MethodPost, path, body)
}

// JSON 发起 GET 请求并把响应体解码到 dest。
func (c *Client) JSON(path string, dest any) *httptest.ResponseRecorder {
	c.t.Helper()
	w := c.Get(path)
	if err := json.Unmarshal(w.Body.Bytes(), dest); err != nil {
		c.t.Fatalf("risetest: decode json %s: %v (body=%s)", path, err, w.Body.String())
	}
	return w
}

// AssertStatus 断言状态码。
func (c *Client) AssertStatus(w *httptest.ResponseRecorder, code int) {
	c.t.Helper()
	if w.Code != code {
		c.t.Fatalf("risetest: status want %d got %d (body=%s)", code, w.Code, w.Body.String())
	}
}
