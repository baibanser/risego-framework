package rise

import (
	"bytes"
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// dispatcher 模板对应 ThinkPHP 的 dispatch_success_tmpl / dispatch_error_tmpl。
//
// 设计取舍：不引入前端依赖（TP 原版用了 jQuery + layer），只用纯 HTML + CSS +
// 一行 JS。理由：后台管理系统迁移时经常把模板换掉，自带 jQuery 反而增加冲突面；
// 而这段跳转页真实的使用场景只有「表单提交后用 3 秒提示再跳转」。
const dispatchTemplate = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}}</title>
<style>
  body { margin:0; font: 14px/1.6 -apple-system,"PingFang SC","Microsoft YaHei",sans-serif;
         background:#f5f6f8; color:#333; display:flex; align-items:center;
         justify-content:center; min-height:100vh; }
  .box { background:#fff; border-radius:8px; padding:40px 48px; min-width:320px;
         max-width:560px; text-align:center; box-shadow:0 2px 12px rgba(0,0,0,.08); }
  .icon { font-size:44px; line-height:1; margin-bottom:16px; }
  .ok .icon   { color:#52c41a; }
  .fail .icon { color:#ff4d4f; }
  .msg { font-size:16px; margin-bottom:8px; word-break:break-word; }
  .tip { color:#999; font-size:13px; }
  .tip a { color:#1677ff; text-decoration:none; }
</style>
</head>
<body>
<div class="box {{if .Success}}ok{{else}}fail{{end}}">
  <div class="icon">{{if .Success}}✓{{else}}✕{{end}}</div>
  <div class="msg">{{.Msg}}</div>
  <div class="tip">
    {{if .URL}}<span id="tip">页面将在 <b id="wait">{{.Wait}}</b> 秒后自动跳转</span>，
    <a id="href" href="{{.URL}}">立即跳转</a>{{else}}<span id="tip"><b id="wait">{{.Wait}}</b> 秒后返回</span>{{end}}
  </div>
</div>
<script>
(function(){
  var wait = document.getElementById('wait'),
      href = document.getElementById('href');
  var sec = {{.Wait}};
  var t = setInterval(function(){
    sec--;
    if (wait) wait.innerHTML = sec;
    if (sec <= 0) {
      clearInterval(t);
      {{if .URL}}location.href = {{.URLJS}};{{else}}history.back();{{end}}
    }
  }, 1000);
})();
</script>
</body>
</html>`

var dispatchTmpl = template.Must(template.New("dispatch").Parse(dispatchTemplate))

// DispatchData 是跳转页的渲染数据。
type DispatchData struct {
	Success bool
	Msg     string
	URL     string
	URLJS   template.JS
	Wait    int
	Title   string
}

// Result 构造 ThinkPHP 风格的 API 返回（对应 TP 的 result()）。
//
//	code    业务码，0 表示成功
//	msg     提示信息
//	data    业务数据
func Result(data any, code int, msg string) map[string]any {
	return map[string]any{
		"code": code,
		"msg":  msg,
		"time": time.Now().Unix(),
		"data": data,
	}
}

// dispatch 构造 success / error 共用的响应。
//
// 与 ThinkPHP 一致的行为：
//   - AJAX / JSON 请求：返回 {code, msg, data, url, wait} JSON
//   - 普通页面请求：渲染跳转页，等待 wait 秒后跳转
//
// 差别在于 TP 通过抛异常中断后续代码，这里返回 *Response 由调用方 return。
// 对使用者更清晰：`return c.Success("保存成功", "/user")`。
func (c *Context) dispatch(success bool, msg, url string, data any, wait int) *Response {
	if wait < 0 {
		wait = 0
	}

	code := 0
	if success {
		code = 1
	}

	// url 为空时给 TP 的默认语义：
	//   成功 → 上一页（HTTP_REFERER）；失败 → 后退
	if url == "" && success {
		url = c.GetHeader("Referer")
	}
	// Referer 来自请求头：任何能改它的环节都可能塞进 javascript:/data:。
	// 统一过滤一次，页面跳转与 JSON 返回共用同一份判定。
	url = safeJumpURL(url)

	payload := map[string]any{
		"code": code,
		"msg":  msg,
		"data": data,
		"url":  url,
		"wait": wait,
	}

	// AJAX 或显式要求 JSON 时走 JSON
	if c.IsAjax() || c.wantsJSON() {
		return JSON(payload)
	}

	title := "操作失败"
	if success {
		title = "操作成功"
	}

	var buf bytes.Buffer
	err := dispatchTmpl.Execute(&buf, DispatchData{
		Success: success,
		Msg:     msg,
		URL:     url,
		URLJS:   template.JS(strconvQuote(url)),
		Wait:    wait,
		Title:   title,
	})
	if err != nil {
		// 模板写死，渲染失败说明程序有 bug；退化到 JSON 也不该返回空页
		return JSON(payload)
	}

	return &Response{
		Status:      http.StatusOK,
		Header:      http.Header{},
		Body:        buf.Bytes(),
		ContentType: TypeHTML,
	}
}

// wantsJSON 判断客户端是否接受 JSON（Accept 头）。
func (c *Context) wantsJSON() bool {
	return strings.Contains(strings.ToLower(c.GetHeader("Accept")), "json")
}

// strconvQuote 把字符串转成可安全嵌入 JS 的双引号字面量。
//
// 用 json.Marshal 而不是手写转义：它已经正确处理引号、反斜杠、
// 控制字符与 U+2028/U+2029（这三个在 JS 字符串里会断行）。
func strconvQuote(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(b)
}

// safeJumpURL 只放行相对地址与 http/https 绝对地址。
//
// 跳转目标最终写进 location.href。html/template 的上下文转义与 json.Marshal
// 只处理"引号/换行"这类破坏字面量的问题，拦不住 "javascript:alert(1)"——
// 它在 JS 字符串里完全合法，执行时才是脚本。只有 scheme 白名单能挡住。
func safeJumpURL(u string) string {
	if u == "" {
		return ""
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return ""
	}
	if parsed.Scheme == "" {
		// D2：协议相对地址（"//evil.com/phish"）scheme 解析为空，但浏览器
		// 会按当前协议补全后跳到外域——注释原本只考虑了「不执行脚本」，
		// 漏了跨域导航这个钓鱼向量。按不可信地址处理，直接拒绝。
		if strings.HasPrefix(u, "//") {
			return ""
		}
		return u // 相对路径
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
		return u
	default:
		return ""
	}
}

// Success 操作成功跳转（对应 ThinkPHP 的 $this->success()）。
//
//	return c.Success("保存成功")              // 回到上一页
//	return c.Success("保存成功", "/user")     // 跳指定地址
//	return c.Success("保存成功", "/user", 2)  // 指定等待秒数
//
// AJAX 请求返回 {"code":1,"msg":"...","url":"...","wait":3}；
// 普通页面请求渲染跳转页。
func (c *Context) Success(msg string, args ...any) *Response {
	url, wait := pickJumpArgs(args)
	return c.dispatch(true, msg, url, nil, wait)
}

// Error 操作失败跳转（对应 ThinkPHP 的 $this->error()）。
//
//	return c.Error("库存不足")            // 提示后后退
//	return c.Error("库存不足", "/cart")   // 跳指定地址
func (c *Context) Error(msg string, args ...any) *Response {
	url, wait := pickJumpArgs(args)
	return c.dispatch(false, msg, url, nil, wait)
}

// Result 构造 API 返回并立即输出（对应 ThinkPHP 的 $this->result()）。
func (c *Context) Result(data any, code int, msg string) *Response {
	return JSON(Result(data, code, msg))
}

// pickJumpArgs 解析 success/error 的可选参数：url 与 wait。
//
// 参数形态覆盖 TP 的常见用法：
//
//	Success("ok")
//	Success("ok", "/user")
//	Success("ok", "/user", 2)
//
// string 一律视为 url、int 一律视为 wait，与位置无关——TP 固定签名
// success(msg, url, wait) 迁移过来的笔误（如 Success("ok", 2, "/user")
// 把秒数写在前）不再静默丢掉 url（审查 D5）。
func pickJumpArgs(args []any) (url string, wait int) {
	wait = 3 // TP 默认 3 秒
	for _, a := range args {
		switch v := a.(type) {
		case string:
			url = v
		case int:
			wait = v
		}
	}
	return url, wait
}
