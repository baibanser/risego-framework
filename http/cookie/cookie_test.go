package cookie_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego-framework/http/cookie"
)

const testSecret = "0123456789abcdef0123456789abcdef" // 32 字节

func newJar(t *testing.T) *cookie.Jar {
	t.Helper()
	secret, err := cookie.ParseSecret(testSecret)
	if err != nil {
		t.Fatalf("密钥解析失败: %v", err)
	}
	return cookie.New(cookie.Options{Secret: secret})
}

// 写进去能读出来，且值被签名（不是明文）。
func TestSetAndGet(t *testing.T) {
	jar := newJar(t)

	w := httptest.NewRecorder()
	jar.Value(w, "theme", "dark")

	// 从响应里取出 Cookie 再构造请求
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("应写入 1 个 Cookie，实际 %d", len(cookies))
	}
	if strings.Contains(cookies[0].Value, "dark") {
		t.Fatalf("值不应明文出现: %s", cookies[0].Value)
	}

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(cookies[0])

	v, ok := jar.Get(r, "theme")
	if !ok || v != "dark" {
		t.Fatalf("读取失败: %q ok=%v", v, ok)
	}
}

// 篡改 Cookie 必须验签失败。
func TestTamperedCookieRejected(t *testing.T) {
	jar := newJar(t)

	w := httptest.NewRecorder()
	jar.Value(w, "role", "user")
	ck := w.Result().Cookies()[0]

	// 把 base64 部分改成 admin
	parts := strings.Split(ck.Value, "|")
	if len(parts) != 3 {
		t.Fatalf("Cookie 格式不符: %s", ck.Value)
	}
	parts[0] = "YWRtaW4" // "admin"
	forged := &http.Cookie{Name: "role", Value: strings.Join(parts, "|")}

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(forged)

	if v, ok := jar.Get(r, "role"); ok {
		t.Fatalf("篡改的 Cookie 不应通过验签，却读出了 %q", v)
	}
}

// 换密钥后旧 Cookie 失效——这正是签名的作用。
func TestDifferentSecretRejects(t *testing.T) {
	jar1 := newJar(t)

	w := httptest.NewRecorder()
	jar1.Value(w, "k", "v")
	ck := w.Result().Cookies()[0]

	other, _ := cookie.ParseSecret("ffffffffffffffffffffffffffffffff")
	jar2 := cookie.New(cookie.Options{Secret: other})

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(ck)

	if _, ok := jar2.Get(r, "k"); ok {
		t.Fatal("不同密钥不应验签通过")
	}
}

func TestDelete(t *testing.T) {
	jar := newJar(t)
	w := httptest.NewRecorder()
	jar.Delete(w, "theme")

	ck := w.Result().Cookies()[0]
	if ck.MaxAge >= 0 {
		t.Fatalf("Delete 应设置 MaxAge<0，实际 %d", ck.MaxAge)
	}
}

func TestForever(t *testing.T) {
	jar := newJar(t)
	w := httptest.NewRecorder()
	jar.Forever(w, "remember", "token")

	ck := w.Result().Cookies()[0]
	if ck.MaxAge <= 0 {
		t.Fatalf("Forever 应设置正的 MaxAge，实际 %d", ck.MaxAge)
	}
}

// HttpOnly 默认开启：JS 读不到的 Cookie 能大幅降低 XSS 窃取面。
func TestHTTPOnlyDefault(t *testing.T) {
	jar := newJar(t)
	w := httptest.NewRecorder()
	jar.Value(w, "a", "1")

	if !w.Result().Cookies()[0].HttpOnly {
		t.Fatal("默认应开启 HttpOnly")
	}

	// 显式关闭
	w = httptest.NewRecorder()
	jar.Value(w, "b", "2", cookie.HTTPOnly(false))
	if w.Result().Cookies()[0].HttpOnly {
		t.Fatal("HTTPOnly(false) 应关闭")
	}
}

func TestMaxAge(t *testing.T) {
	jar := newJar(t)
	w := httptest.NewRecorder()
	jar.Value(w, "k", "v", cookie.MaxAge(time.Hour))

	ck := w.Result().Cookies()[0]
	if ck.MaxAge != 3600 {
		t.Fatalf("MaxAge 期望 3600，实际 %d", ck.MaxAge)
	}
	if ck.Expires.IsZero() {
		t.Fatal("持久 Cookie 应设置 Expires")
	}
}

// 中文与特殊字符经过 base64 后不应破坏 Cookie 语法。
func TestNonASCIIValue(t *testing.T) {
	jar := newJar(t)
	w := httptest.NewRecorder()
	jar.Value(w, "name", "张三 & 李四; =")

	ck := w.Result().Cookies()[0]
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(ck)

	if v, ok := jar.Get(r, "name"); !ok || v != "张三 & 李四; =" {
		t.Fatalf("非 ASCII 值往返失败: %q ok=%v", v, ok)
	}
}

// 未配置密钥时不做签名（明确降级，不是静默出错）。
func TestNoSecret(t *testing.T) {
	jar := cookie.New(cookie.Options{})

	w := httptest.NewRecorder()
	jar.Value(w, "k", "plain")

	ck := w.Result().Cookies()[0]
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(ck)

	if v, ok := jar.Get(r, "k"); !ok || v != "plain" {
		t.Fatalf("无密钥模式读取失败: %q", v)
	}
}

// 弱密钥必须在启动期报错，而不是上线后才发现。
func TestParseSecretValidation(t *testing.T) {
	if _, err := cookie.ParseSecret(""); err == nil {
		t.Fatal("空密钥应报错")
	}
	if _, err := cookie.ParseSecret("short"); err == nil {
		t.Fatal("过短密钥应报错")
	}
	if _, err := cookie.ParseSecret(testSecret); err != nil {
		t.Fatalf("合法密钥不应报错: %v", err)
	}
}

// 不存在的 Cookie 返回 ok=false。
func TestMissingCookie(t *testing.T) {
	jar := newJar(t)
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	if _, ok := jar.Get(r, "nope"); ok {
		t.Fatal("不存在的 Cookie 应返回 ok=false")
	}
}
