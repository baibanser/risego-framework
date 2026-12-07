package rise_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/risetest"
	"github.com/baibanser/risego-framework/validate"
)

// success/error 的核心契约：同样是「操作成功」，AJAX 请求拿 JSON，
// 页面请求拿跳转页。两者都要带上 url 与 wait，否则前端无法跳转。
func TestDispatchSuccessJSON(t *testing.T) {
	app := risetest.New(t)
	app.Get("/save", func(c *rise.Context) (any, error) {
		return c.Success("保存成功", "/user/list", 2), nil
	})

	resp := app.Client().RequestWith(http.MethodGet, "/save", map[string]string{
		"X-Requested-With": "XMLHttpRequest",
	})

	if resp.Code != http.StatusOK {
		t.Fatalf("状态码期望 200，实际 %d", resp.Code)
	}
	if ct := resp.Header().Get("Content-Type"); !strings.Contains(ct, "json") {
		t.Fatalf("AJAX 请求应返回 JSON，实际 %s", ct)
	}

	var body map[string]any
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("JSON 解析失败: %v", err)
	}
	if body["code"] != float64(1) {
		t.Fatalf("success 的 code 应为 1，实际 %v", body["code"])
	}
	if body["msg"] != "保存成功" {
		t.Fatalf("msg 不符: %v", body["msg"])
	}
	if body["url"] != "/user/list" {
		t.Fatalf("url 不符: %v", body["url"])
	}
	if body["wait"] != float64(2) {
		t.Fatalf("wait 不符: %v", body["wait"])
	}
}

func TestDispatchSuccessHTML(t *testing.T) {
	app := risetest.New(t)
	app.Get("/save", func(c *rise.Context) (any, error) {
		return c.Success("保存成功", "/user/list", 2), nil
	})

	resp := app.Client().Get("/save")

	if ct := resp.Header().Get("Content-Type"); !strings.Contains(ct, "html") {
		t.Fatalf("页面请求应返回 HTML，实际 %s", ct)
	}
	body := resp.Body.String()
	if !strings.Contains(body, "保存成功") {
		t.Fatalf("跳转页缺少提示语:\n%s", body)
	}
	if !strings.Contains(body, "/user/list") {
		t.Fatalf("跳转页缺少跳转地址:\n%s", body)
	}
	if !strings.Contains(body, "操作成功") {
		t.Fatalf("跳转页缺少标题:\n%s", body)
	}
}

func TestDispatchError(t *testing.T) {
	app := risetest.New(t)
	app.Get("/fail", func(c *rise.Context) (any, error) {
		return c.Error("库存不足"), nil
	})

	resp := app.Client().RequestWith(http.MethodGet, "/fail", map[string]string{
		"X-Requested-With": "XMLHttpRequest",
	})

	var body map[string]any
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("JSON 解析失败: %v", err)
	}
	if body["code"] != float64(0) {
		t.Fatalf("error 的 code 应为 0，实际 %v", body["code"])
	}
	if body["wait"] != float64(3) {
		t.Fatalf("默认 wait 应为 3，实际 %v", body["wait"])
	}
}

// url 里含引号、反斜杠等字符时，不能破坏内联 JS。
func TestDispatchEscapesURLInJS(t *testing.T) {
	app := risetest.New(t)
	app.Get("/save", func(c *rise.Context) (any, error) {
		return c.Success("ok", `/x?a="1"&b=\2`, 1), nil
	})

	body := app.Client().Get("/save").Body.String()
	if strings.Contains(body, `href="/x?a="1"`) {
		t.Fatalf("URL 未正确转义，可能破坏 HTML 属性:\n%s", body)
	}
	if !strings.Contains(body, `\u0022`) && !strings.Contains(body, "&quot;") && !strings.Contains(body, `\"`) {
		t.Fatalf("内联 JS 里的引号未转义:\n%s", body)
	}
}

// c.Validate 直接吃请求参数，不用手动组装 map。
func TestContextValidate(t *testing.T) {
	app := risetest.New(t)
	app.Post("/user", func(c *rise.Context) (any, error) {
		err := c.Validate(validate.Rules{
			"name":  "require|max:5",
			"email": "require|email",
		})
		if err != nil {
			return c.JSON(map[string]any{"err": err.Error()}), nil
		}
		return map[string]any{"ok": true}, nil
	})

	// 全部合法
	resp := app.Client().Post("/user", formBody(map[string]string{"name": "bob", "email": "bob@example.com"}))
	if !strings.Contains(resp.Body.String(), `"ok":true`) {
		t.Fatalf("合法参数应通过校验: %s", resp.Body.String())
	}

	// email 非法
	resp = app.Client().Post("/user", formBody(map[string]string{"name": "bob", "email": "not-an-email"}))
	if !strings.Contains(resp.Body.String(), "err") {
		t.Fatalf("非法 email 应被拒绝: %s", resp.Body.String())
	}
}

// Referer 不是可信输入：javascript:/data: 目标必须被丢弃，不能进 location.href。
func TestDispatchRejectsScriptReferer(t *testing.T) {
	app := risetest.New(t)
	app.Get("/save", func(c *rise.Context) (any, error) {
		return c.Success("保存成功"), nil
	})

	const bad = "javascript:alert(1)"

	// 页面请求：正文里不能出现脚本 scheme
	page := app.Client().RequestWith(http.MethodGet, "/save", map[string]string{"Referer": bad})
	if strings.Contains(page.Body.String(), bad) {
		t.Fatalf("跳转页不应包含 javascript: 目标:\n%s", page.Body.String())
	}

	// AJAX：JSON 的 url 必须是空串
	ajax := app.Client().RequestWith(http.MethodGet, "/save", map[string]string{
		"Referer":          bad,
		"X-Requested-With": "XMLHttpRequest",
	})
	var body map[string]any
	if err := json.Unmarshal(ajax.Body.Bytes(), &body); err != nil {
		t.Fatalf("JSON 解析失败: %v", err)
	}
	if body["url"] != "" {
		t.Fatalf("非法 scheme 的 url 应为空，实际 %v", body["url"])
	}

	// 合法 Referer 仍要透传（回归保护）
	ok := app.Client().RequestWith(http.MethodGet, "/save", map[string]string{
		"Referer": "https://example.com/list",
	})
	if !strings.Contains(ok.Body.String(), "https://example.com/list") {
		t.Fatalf("合法 Referer 应透传:\n%s", ok.Body.String())
	}
}

// formBody 构造 application/x-www-form-urlencoded 请求体。
func formBody(fields map[string]string) io.Reader {
	vals := url.Values{}
	for k, v := range fields {
		vals.Set(k, v)
	}
	return strings.NewReader(vals.Encode())
}

// ── Fix-3 回归（审查 D2/D5）──────────────────────────────────────────

// D2 回归：协议相对 Referer（"//evil.com"）按跨域拒绝，不得进跳转目标。
func TestDispatchRejectsProtocolRelativeReferer(t *testing.T) {
	app := risetest.New(t)
	app.Get("/save", func(c *rise.Context) (any, error) {
		return c.Success("保存成功"), nil
	})

	const bad = "//evil.example.com/phish"
	ajax := app.Client().RequestWith(http.MethodGet, "/save", map[string]string{
		"Referer":          bad,
		"X-Requested-With": "XMLHttpRequest",
	})
	var body map[string]any
	if err := json.Unmarshal(ajax.Body.Bytes(), &body); err != nil {
		t.Fatalf("JSON 解析失败: %v", err)
	}
	if body["url"] == bad {
		t.Fatalf("协议相对地址应被拒绝，实际透传 %v", body["url"])
	}
	if body["url"] != "" {
		t.Fatalf("拒绝后 url 应为空串，实际 %v", body["url"])
	}
}

// D5 回归：Success 参数序笔误（秒数在前）不再静默丢 url。
func TestDispatchStringArgPositionTolerant(t *testing.T) {
	app := risetest.New(t)
	app.Get("/save", func(c *rise.Context) (any, error) {
		// 笔误形态：wait 写在前、url 在后——TP 固定签名迁移常见
		return c.Success("保存成功", 2, "/user"), nil
	})

	resp := app.Client().RequestWith(http.MethodGet, "/save", map[string]string{
		"X-Requested-With": "XMLHttpRequest",
	})
	var body map[string]any
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("JSON 解析失败: %v", err)
	}
	if body["url"] != "/user" {
		t.Fatalf("string 参数应识别为 url，实际 %v", body["url"])
	}
	if body["wait"] != float64(2) {
		t.Fatalf("wait 应为 2，实际 %v", body["wait"])
	}
}
