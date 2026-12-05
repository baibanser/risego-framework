package rise

import (
	"encoding/json"
	"html/template"
	"net/http"
	"strconv"
)

// 与 ThinkPHP 的 default_return_type 对应的内容类型常量。
const (
	TypeJSON = "application/json; charset=utf-8"
	TypeHTML = "text/html; charset=utf-8"
	TypeText = "text/plain; charset=utf-8"
	TypeXML  = "application/xml; charset=utf-8"
	TypeBin  = "application/octet-stream"
)

// Response 是框架统一的响应载体，控制器可显式返回它来接管状态码与响应头。
type Response struct {
	Status      int
	Header      http.Header
	Body        []byte
	ContentType string
}

// NewResponse 构造一个 200 + 原始字节的响应。
func NewResponse(body []byte) *Response {
	return &Response{Status: http.StatusOK, Header: http.Header{}, Body: body, ContentType: TypeBin}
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
