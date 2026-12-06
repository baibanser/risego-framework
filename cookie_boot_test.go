package rise_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	rise "github.com/baibanser/risego-framework"
)

const testKey32 = "0123456789abcdef0123456789abcdef" // 恰好 32 字节

// bootCookieApp 起一个带 app.key 的应用，注册 set/get/del 三个端点。
func bootCookieApp(t *testing.T, extra string) (*rise.App, error) {
	t.Helper()
	dir := t.TempDir()
	writeConfig(t, dir, `
app:
  name: demo
  env: local
  debug: true
`+extra)

	app := rise.New()
	err := app.Boot(rise.WithBasePath(dir))
	if err != nil {
		return nil, err
	}
	t.Cleanup(func() { _ = app.Close() })

	app.Get("/set", func(c *rise.Context) (any, error) {
		c.SetCookie("theme", "dark")
		return "ok", nil
	})
	app.Get("/get", func(c *rise.Context) (any, error) {
		v, ok := c.Cookie("theme")
		if !ok {
			return map[string]any{"trusted": false}, nil
		}
		return map[string]any{"trusted": true, "value": v}, nil
	})
	app.Get("/del", func(c *rise.Context) (any, error) {
		c.DeleteCookie("theme")
		return "ok", nil
	})
	return app, nil
}

func doReq(t *testing.T, app *rise.App, method, path string, cookies []*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	return rec
}

// 配置 app.key 后：写入的 Cookie 带签名，回读验签通过且值一致。
func TestCookieSignedRoundtrip(t *testing.T) {
	app, err := bootCookieApp(t, "  key: \""+testKey32+"\"\n")
	if err != nil {
		t.Fatalf("Boot 失败: %v", err)
	}

	setRec := doReq(t, app, http.MethodGet, "/set", nil)
	cks := setRec.Result().Cookies()
	if len(cks) == 0 {
		t.Fatal("SetCookie 未产生 Set-Cookie 头")
	}

	getRec := doReq(t, app, http.MethodGet, "/get", cks)
	body := getRec.Body.String()
	if !strings.Contains(body, `"trusted":true`) || !strings.Contains(body, `"value":"dark"`) {
		t.Fatalf("验签回读失败: %s", body)
	}
}

// 篡改签名后的 Cookie：ok=false，不抛出原值。
func TestCookieRejectsTampered(t *testing.T) {
	app, err := bootCookieApp(t, "  key: \""+testKey32+"\"\n")
	if err != nil {
		t.Fatalf("Boot 失败: %v", err)
	}

	setRec := doReq(t, app, http.MethodGet, "/set", nil)
	ck := setRec.Result().Cookies()[0]
	// 篡改值部分（保留三段式结构，改中间时间戳会让签名失配）
	tampered := *ck
	parts := strings.Split(ck.Value, "|")
	if len(parts) == 3 {
		tampered.Value = parts[0] + "|999|" + parts[2]
	} else {
		tampered.Value = ck.Value + "x"
	}

	getRec := doReq(t, app, http.MethodGet, "/get", []*http.Cookie{&tampered})
	if !strings.Contains(getRec.Body.String(), `"trusted":false`) {
		t.Fatalf("被篡改的 Cookie 未被拒绝: %s", getRec.Body.String())
	}
}

// 密钥不足 32 字节：启动直接失败（弱密钥不能静默使用）。
func TestCookieWeakKeyFailsBoot(t *testing.T) {
	_, err := bootCookieApp(t, "  key: \"too-short\"\n")
	if err == nil {
		t.Fatal("弱密钥应导致 Boot 失败")
	}
	if !strings.Contains(err.Error(), "app.key") {
		t.Fatalf("错误信息应指明 app.key: %v", err)
	}
}

// 未配置密钥：启动成功（降级为不签名），读写仍可用。
func TestCookieUnsignedFallback(t *testing.T) {
	app, err := bootCookieApp(t, "")
	if err != nil {
		t.Fatalf("未配置 app.key 不应导致 Boot 失败: %v", err)
	}

	setRec := doReq(t, app, http.MethodGet, "/set", nil)
	getRec := doReq(t, app, http.MethodGet, "/get", setRec.Result().Cookies())
	if !strings.Contains(getRec.Body.String(), `"value":"dark"`) {
		t.Fatalf("未签名模式回读失败: %s", getRec.Body.String())
	}
}

// 环境变量 APP_KEY 覆盖 app.key（ApplyEnv 按大写键名直接匹配）。
func TestCookieKeyFromEnv(t *testing.T) {
	t.Setenv("APP_KEY", testKey32)
	app, err := bootCookieApp(t, "")
	if err != nil {
		t.Fatalf("Boot 失败: %v", err)
	}

	setRec := doReq(t, app, http.MethodGet, "/set", nil)
	ck := setRec.Result().Cookies()[0]
	if !strings.Contains(ck.Value, "|") {
		t.Fatalf("APP_KEY 生效时 Cookie 应带签名（三段式）: %q", ck.Value)
	}
	_ = fmt.Sprint() // 保持 fmt 引用（如未来断言需要）
}
