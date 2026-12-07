package rise_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	rise "github.com/baibanser/risego-framework"
)

// 审查报告 P11 回归：Context.IP() 默认只信 RemoteAddr；
// 配置 app.trusted_proxies 后，仅直连可信时按「右起第一个不可信跳」解析 XFF。
func TestIPTrustedProxies(t *testing.T) {
	mkApp := func(cfg string) *rise.App {
		dir := t.TempDir()
		writeConfig(t, dir, cfg)
		app := rise.New()
		if err := app.Boot(rise.WithBasePath(dir)); err != nil {
			t.Fatalf("Boot 失败: %v", err)
		}
		t.Cleanup(func() { _ = app.Close() })
		app.Get("/ip", func(c *rise.Context) (any, error) {
			return map[string]string{"ip": c.IP()}, nil
		})
		return app
	}

	req := func(app *rise.App, remoteAddr, xff string) string {
		r := httptest.NewRequest(http.MethodGet, "/ip", nil)
		r.RemoteAddr = remoteAddr
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, r)
		return rec.Body.String()
	}

	// 未配置可信代理：XFF 一律不信任（客户端可伪造）
	app := mkApp(`
app:
  name: demo
  env: local
  debug: true
`)
	if body := req(app, "203.0.113.9:1234", "9.9.9.9"); !strings.Contains(body, "203.0.113.9") {
		t.Fatalf("未配置可信代理时应返回 RemoteAddr，got %s", body)
	}

	// 配置可信代理 + 直连可信：解析 XFF
	app2 := mkApp(`
app:
  name: demo
  env: local
  debug: true
  trusted_proxies:
    - 10.0.0.0/8
`)
	// XFF 多级：右起第一个不可信跳即客户端
	if body := req(app2, "10.1.2.3:5678", "9.9.9.9, 10.0.0.2"); !strings.Contains(body, "9.9.9.9") {
		t.Fatalf("可信代理链应取右起第一个不可信跳，got %s", body)
	}
	// 直连不可信：忽略 XFF
	if body := req(app2, "203.0.113.9:1234", "9.9.9.9"); !strings.Contains(body, "203.0.113.9") {
		t.Fatalf("直连不可信时应返回 RemoteAddr，got %s", body)
	}
	// 无 XFF：返回直连
	if body := req(app2, "10.1.2.3:5678", ""); !strings.Contains(body, "10.1.2.3") {
		t.Fatalf("无 XFF 应返回直连地址，got %s", body)
	}

	// 非法条目必须跳过：不是 IP 就没有可信性可言，不能原样返回给调用方
	// （限流键/封禁名单/审计日志都会被污染）。
	if body := req(app2, "10.1.2.3:5678", "garbage, 198.51.100.7"); !strings.Contains(body, "198.51.100.7") {
		t.Fatalf("应跳过非法条目并取右侧第一个合法 IP，got %s", body)
	}
	// 全部非法：回退直连地址，绝不把 "garbage" 当 IP 返回
	if body := req(app2, "10.1.2.3:5678", "garbage"); !strings.Contains(body, "10.1.2.3") ||
		strings.Contains(body, "garbage") {
		t.Fatalf("XFF 全非法时应回退直连地址，got %s", body)
	}
	// host:port 形态的 IPv6 条目
	if body := req(app2, "10.1.2.3:5678", "[2001:db8::1]:443"); !strings.Contains(body, "2001:db8::1") {
		t.Fatalf("IPv6 条目应剥离端口，got %s", body)
	}
}
