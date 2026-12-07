// Package exception 提供带调试页的错误渲染器。
//
// 对应 ThinkPHP 的 app_debug 错误页，但信息更聚焦：
// 请求、错误、堆栈，三个区块讲清发生了什么。
package exception

import (
	"fmt"
	"html"
	"net/http"
	"runtime"
	"runtime/debug"
	"strings"

	rise "github.com/baibanser/risego-framework"
)

// Renderer 实现 rise.ErrorRenderer。
type Renderer struct {
	// Debug 为真时输出 HTML 调试页，否则只输出 JSON。
	Debug bool
}

var _ rise.ErrorRenderer = (*Renderer)(nil)

// Render 渲染错误响应。
func (r *Renderer) Render(c *rise.Context, err error) {
	code, msg := rise.StatusOf(err)

	// AJAX / 声明要 JSON 的请求永远返回 JSON，避免前端拿到一页 HTML
	if !r.Debug || c.IsAjax() || wantsJSON(c) {
		_ = rise.JSON(map[string]any{"code": code, "msg": msg}, code).WriteTo(c.Writer)
		return
	}

	page := renderPage(c, code, msg, err)
	_ = rise.HTML(page).SetStatus(code).WriteTo(c.Writer)
}

func wantsJSON(c *rise.Context) bool {
	accept := c.GetHeader("Accept")
	return strings.Contains(accept, "application/json")
}

func renderPage(c *rise.Context, code int, msg string, err error) string {
	var b strings.Builder
	b.Grow(4096)

	title := fmt.Sprintf("%d · %s", code, http.StatusText(code))

	b.WriteString(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">`)
	b.WriteString(`<meta name="viewport" content="width=device-width,initial-scale=1">`)
	fmt.Fprintf(&b, `<title>%s · RiseGo</title>`, html.EscapeString(title))
	b.WriteString(`<style>
:root{color-scheme:light dark}
*{box-sizing:border-box}
body{margin:0;padding:40px 24px;font:14px/1.65 -apple-system,BlinkMacSystemFont,"Segoe UI",system-ui,sans-serif;
     background:#fbfbfa;color:#1a1a1a}
.wrap{max-width:920px;margin:0 auto}
h1{margin:0 0 4px;font-size:20px;font-weight:600}
.badge{display:inline-block;padding:2px 8px;border-radius:6px;background:#fdecec;color:#b42318;
       font-size:12px;font-weight:500;margin-bottom:14px}
.msg{margin:0 0 24px;font-size:15px;color:#444}
section{margin-bottom:22px}
h2{margin:0 0 8px;font-size:12px;font-weight:600;letter-spacing:.04em;text-transform:uppercase;color:#777}
pre{margin:0;padding:14px 16px;background:#fff;border:1px solid #e6e6e3;border-radius:10px;
    overflow:auto;font:12px/1.6 ui-monospace,SFMono-Regular,Menlo,monospace;white-space:pre-wrap;word-break:break-word}
table{border-collapse:collapse;width:100%;background:#fff;border:1px solid #e6e6e3;border-radius:10px;overflow:hidden}
td{padding:8px 14px;border-bottom:1px solid #f0f0ed;font-size:13px;vertical-align:top}
tr:last-child td{border-bottom:0}
td:first-child{width:150px;color:#777}
.foot{margin-top:32px;color:#999;font-size:12px}
@media (prefers-color-scheme:dark){
 body{background:#131313;color:#ededed}
 .badge{background:#3a1715;color:#ff9b91}
 .msg{color:#b4b4b4}
 pre,table{background:#1b1b1b;border-color:#2c2c2c}
 td{border-color:#262626}
 td:first-child,h2,.foot{color:#8a8a8a}
}
</style></head><body><div class="wrap">`)

	fmt.Fprintf(&b, `<span class="badge">%s</span>`, html.EscapeString(title))
	fmt.Fprintf(&b, `<h1>%s</h1>`, html.EscapeString(msg))
	fmt.Fprintf(&b, `<p class="msg">%s</p>`, html.EscapeString(err.Error()))

	b.WriteString(`<section><h2>Request</h2><table>`)
	row(&b, "Method", c.Method)
	row(&b, "URL", c.URL.RequestURI())
	row(&b, "IP", c.IP())
	row(&b, "User-Agent", c.GetHeader("User-Agent"))
	b.WriteString(`</table></section>`)

	if q := c.URL.RawQuery; q != "" {
		b.WriteString(`<section><h2>Query</h2><pre>` + html.EscapeString(q) + `</pre></section>`)
	}

	b.WriteString(`<section><h2>Stack</h2><pre>`)
	b.WriteString(html.EscapeString(cleanStack(debug.Stack())))
	b.WriteString(`</pre></section>`)

	fmt.Fprintf(&b, `<div class="foot">RiseGo · %s · %s/%s</div>`, runtime.Version(), runtime.GOOS, runtime.GOARCH)
	b.WriteString(`</div></body></html>`)
	return b.String()
}

func row(b *strings.Builder, k, v string) {
	fmt.Fprintf(b, `<tr><td>%s</td><td>%s</td></tr>`, html.EscapeString(k), html.EscapeString(v))
}

// cleanStack 去掉调试页自身的栈帧，让第一帧就是业务代码。
// Go 栈的每个帧占两行（函数 + 文件位置），两行都要裁。
func cleanStack(raw []byte) string {
	lines := strings.Split(string(raw), "\n")
	for i, l := range lines {
		if strings.Contains(l, "exception.Renderer.Render") {
			// 跳过本帧的函数行与文件行（文件行以 tab 开头）
			skip := i + 1
			if skip < len(lines) && strings.HasPrefix(lines[skip], "\t") {
				skip++
			}
			if skip < len(lines) {
				return strings.Join(lines[skip:], "\n")
			}
			break
		}
	}
	return string(raw)
}
