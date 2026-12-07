package rise_test

// 池外 Context（NewContext 构造、未绑 App）的契约。
//
// 池内请求链路由 ServeHTTP 绑定 app；NewContext 是公开 API，
// 常见于测试与嵌入式场景——快捷方法不应 panic（审查 T2-C1）。

import (
	"net/http"
	"net/http/httptest"
	"testing"

	rise "github.com/baibanser/risego-framework"
)

// C1 回归：Session() 在未绑 app 时退回进程内默认管理器，不再 nil panic。
func TestOfflineContextSession(t *testing.T) {
	c := rise.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

	s := c.Session()
	if s == nil {
		t.Fatal("池外 Session() 应回退默认管理器，实际 nil")
	}
	s.Set("uid", 7)
	if v, ok := s.Get("uid").(int); !ok || v != 7 {
		t.Fatalf("回退会话应可用: %v %v", v, ok)
	}
}

// 池外 Context 的其余快捷方法本就有 Default 兜底——锚定不 panic。
func TestOfflineContextConvenienceMethods(t *testing.T) {
	c := rise.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/?_ajax=1", nil))

	for name, fn := range map[string]func(){
		"Config":    func() { _ = c.Config() },
		"Log":       func() { _ = c.Log() },
		"Cache":     func() { _ = c.Cache() },
		"Lang":      func() { _ = c.Lang() },
		"Events":    func() { _ = c.Events() },
		"CookieJar": func() { _ = c.CookieJar() },
		"IP":        func() { _ = c.IP() },
		"IsAjax":    func() { _ = c.IsAjax() },
	} {
		func() {
			defer func() {
				if rec := recover(); rec != nil {
					t.Fatalf("%s() 不应 panic: %v", name, rec)
				}
			}()
			fn()
		}()
	}
}
