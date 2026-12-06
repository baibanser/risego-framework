package rise

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// 与 ThinkPHP 的 default_return_type 对应的内容类型常量。
const (
	TypeJSON = "application/json; charset=utf-8" // map / slice / struct 的默认输出
	TypeHTML = "text/html; charset=utf-8"        // string 与 template.HTML
	TypeText = "text/plain; charset=utf-8"       // ctx.Text() 与 plain 文本
	TypeXML  = "application/xml; charset=utf-8"  // 需要 XML 输出时显式设置
	TypeBin  = "application/octet-stream"        // []byte 与 io.Reader
)

// Response 是框架统一的响应载体，控制器可显式返回它来接管状态码与响应头。
type Response struct {
	Status      int
	Header      http.Header
	Body        []byte
	ContentType string
}

// SetHeader 链式设置响应头。
func (r *Response) SetHeader(key, value string) *Response {
	if r.Header == nil {
		r.Header = http.Header{}
	}
	r.Header.Set(key, value)
	return r
}

// SetStatus 链式设置状态码。
func (r *Response) SetStatus(code int) *Response {
	r.Status = code
	return r
}

// WriteTo 把响应写入 http.ResponseWriter。任何 Response 最终都能落到标准库。
func (r *Response) WriteTo(w http.ResponseWriter) error {
	for k, vs := range r.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	ct := r.ContentType
	if ct == "" {
		ct = http.DetectContentType(r.Body)
	}
	w.Header().Set("Content-Type", ct)

	status := r.Status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)

	if _, err := w.Write(r.Body); err != nil {
		return err
	}
	return nil
}

// JSON 构造 JSON 响应。
func JSON(v any, code ...int) *Response {
	status := http.StatusOK
	if len(code) > 0 {
		status = code[0]
	}
	body, err := json.Marshal(v)
	if err != nil {
		return &Response{Status: http.StatusInternalServerError, Header: http.Header{}, Body: []byte(err.Error()), ContentType: TypeText}
	}
	return &Response{Status: status, Header: http.Header{}, Body: body, ContentType: TypeJSON}
}

// Text 构造纯文本响应。
func Text(s string, code ...int) *Response {
	status := http.StatusOK
	if len(code) > 0 {
		status = code[0]
	}
	return &Response{Status: status, Header: http.Header{}, Body: []byte(s), ContentType: TypeText}
}

// HTML 构造 HTML 响应。
func HTML(s string, code ...int) *Response {
	status := http.StatusOK
	if len(code) > 0 {
		status = code[0]
	}
	return &Response{Status: status, Header: http.Header{}, Body: []byte(s), ContentType: TypeHTML}
}

// Redirect 构造重定向响应，默认 302。
func Redirect(url string, code ...int) *Response {
	status := http.StatusFound
	if len(code) > 0 {
		status = code[0]
	}
	return &Response{Status: status, Header: http.Header{"Location": []string{url}}, ContentType: TypeHTML}
}

// NoContent 构造 204 响应。
func NoContent() *Response {
	return &Response{Status: http.StatusNoContent, Header: http.Header{}}
}

// Download 构造文件下载响应（对应 TP 的 download()）。
//
//	name 可省略，默认用文件原名。中文文件名按 RFC 6266/5987 编码，
//	主流浏览器都能正确保存。
//
//	return rise.Download("/tmp/report.csv", "对账单.csv")
//
// 文件读取失败时返回 404 文本响应（下载语义下没有更好的降级）。
func Download(filePath string, name ...string) *Response {
	body, err := os.ReadFile(filePath)
	if err != nil {
		return &Response{
			Status:      http.StatusNotFound,
			Header:      http.Header{},
			Body:        []byte("文件不存在: " + filepath.Base(filePath)),
			ContentType: TypeText,
		}
	}

	filename := filepath.Base(filePath)
	if len(name) > 0 && name[0] != "" {
		filename = name[0]
	}

	r := &Response{Status: http.StatusOK, Header: http.Header{}, Body: body, ContentType: TypeBin}
	r.SetHeader("Content-Disposition", contentDisposition(filename))
	return r
}

// contentDisposition 生成 Content-Disposition 头。
//
// 文件名 ASCII 安全时直接放 filename；否则 filename 用固定兜底
// "download"，真名放 filename*（RFC 5987 编码）——现代浏览器优先读
// filename*，旧客户端拿到兜底名也不至于解析出坏的头部。
func contentDisposition(name string) string {
	ascii := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			return -1
		}
		return r
	}, name)
	if ascii == name && ascii != "" {
		return fmt.Sprintf("attachment; filename=%q", ascii)
	}
	return fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s", "download", url.PathEscape(name))
}

// Negotiate 实现 ThinkPHP 的「返回什么就输出什么」。
//
// 这是整个框架的体验核心：控制器 return 一个 map 就是 JSON，
// return 一个字符串就是 HTML，return nil 就是 204。
//
//	nil                  → 204 No Content
//	*Response            → 原样输出
//	string               → text/html（对应 default_return_type=html）
//	[]byte               → application/octet-stream
//	struct/map/slice/... → application/json
func Negotiate(v any) (*Response, error) {
	switch x := v.(type) {
	case nil:
		return NoContent(), nil

	case *Response:
		return x, nil

	case string:
		return HTML(x), nil

	case template.HTML:
		// 模板引擎的产物已经是安全 HTML，直接输出，不再转义
		return HTML(string(x)), nil

	case []byte:
		return &Response{Status: http.StatusOK, Header: http.Header{}, Body: x, ContentType: TypeBin}, nil

	case int:
		return Text(strconv.Itoa(x)), nil
	case int64:
		return Text(strconv.FormatInt(x, 10)), nil
	case bool:
		return Text(strconv.FormatBool(x)), nil

	default:
		return JSON(v), nil
	}
}
