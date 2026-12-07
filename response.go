package rise

import (
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// 与 ThinkPHP 的 default_return_type 对应的内容类型常量。
const (
	TypeJSON = "application/json; charset=utf-8" // map / slice / struct 的默认输出
	TypeHTML = "text/html; charset=utf-8"        // string 与 template.HTML
	TypeText = "text/plain; charset=utf-8"       // ctx.Text() 与 plain 文本
	TypeXML  = "application/xml; charset=utf-8"  // 需要 XML 输出时显式设置
	TypeBin  = "application/octet-stream"        // []byte 与 io.Reader 流式
)

// Response 是框架统一的响应载体，控制器可显式返回它来接管状态码与响应头。
type Response struct {
	Status      int
	Header      http.Header
	Body        []byte
	ContentType string

	// Content 非 nil 时为流式响应：Body 被忽略，写出改为 io.Copy 逐块进行，
	// 不把整个内容读进内存（大文件导出的正确姿势）。
	//
	//   - 独立调用 WriteTo（无请求上下文）：可 Seek 时设置 Content-Length；
	//   - 请求链路（App 写出响应）：可 Seek 时升级为 http.ServeContent，
	//     免费获得 Range（断点续传/拖动进度条）、If-Modified-Since（配
	//     ModTime）与 206/416 状态语义——此时 Status 字段被 ServeContent
	//     接管（默认 200）。
	//
	// 写出方负责关闭：Content 实现了 io.Closer 时写完（含出错路径）即关。
	Content io.Reader

	// ModTime 是流式内容的最后修改时间，请求链路里作为 Last-Modified
	// 参与 ServeContent 的条件请求判定。零值表示不带。
	ModTime time.Time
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
//
// 无请求上下文的独立路径：流式 Content 走 io.Copy（可 Seek 时带
// Content-Length），但不支持 Range——那需要请求头，App 的请求链路
// 会自动升级为 http.ServeContent。
func (r *Response) WriteTo(w http.ResponseWriter) error {
	r.applyHeader(w)
	status := r.statusOrOK()

	if r.Content == nil {
		w.WriteHeader(status)
		if _, err := w.Write(r.Body); err != nil {
			return err
		}
		return nil
	}
	return r.writeContent(w, status)
}

// statusOrOK 返回显式状态码，未设置时默认 200。
func (r *Response) statusOrOK() int {
	if r.Status == 0 {
		return http.StatusOK
	}
	return r.Status
}

// applyHeader 把响应头与 Content-Type 应用到 w（WriteHeader 之前调用）。
// Body 场景 ContentType 缺省时用内容嗅探；流式场景没有完整内容可嗅探，
// 兜底 octet-stream。
//
// 用户经 SetHeader 显式设置的 Content-Type 优先于 ContentType 字段与
// 内容嗅探——此前无条件 Set 会把它覆盖成嗅探结果（审查 T2-R1a）。
func (r *Response) applyHeader(w http.ResponseWriter) {
	for k, vs := range r.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	if _, has := r.Header["Content-Type"]; has {
		return
	}
	ct := r.ContentType
	if ct == "" {
		if r.Content != nil {
			ct = TypeBin
		} else {
			ct = http.DetectContentType(r.Body)
		}
	}
	w.Header().Set("Content-Type", ct)
}

// writeContent 流式写出 Content。写完（含出错路径）关闭 io.Closer——
// Download 打开的文件句柄由写出方收尾，调用方不需要管。
func (r *Response) writeContent(w http.ResponseWriter, status int) error {
	var src io.Reader = r.Content
	// 可 Seek 时先探总长，设置 Content-Length，避免 go 走 chunked 编码——
	// 客户端拿到确定长度才能显示下载进度条。
	if rs, ok := r.Content.(io.ReadSeeker); ok {
		if size, err := rs.Seek(0, io.SeekEnd); err == nil {
			w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
			if _, err := rs.Seek(0, io.SeekStart); err != nil {
				closeContent(r.Content)
				return err
			}
		}
	}
	w.WriteHeader(status)
	_, copyErr := io.Copy(w, src)
	closeContent(r.Content)
	return copyErr
}

// closeContent 关闭实现了 io.Closer 的内容源，忽略关闭错误（写出错误优先）。
func closeContent(v any) {
	if c, ok := v.(io.Closer); ok {
		_ = c.Close()
	}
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
// 流式实现：只打开文件与取元信息，写出时经 io.Copy / ServeContent
// 逐块传输——大文件（CSV 导出、视频）不再整块读进内存；请求链路里
// 自动获得 Range 断点续传与 Last-Modified 条件请求。
//
// 文件打开失败（含路径是目录）时返回 404 文本响应（下载语义下没有
// 更好的降级），判定发生在构造期——与此前行为一致。
func Download(filePath string, name ...string) *Response {
	f, err := os.Open(filePath)
	if err != nil {
		return downloadNotFound(filePath)
	}
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		_ = f.Close()
		return downloadNotFound(filePath)
	}

	filename := filepath.Base(filePath)
	if len(name) > 0 && name[0] != "" {
		filename = name[0]
	}

	r := &Response{
		Status:      http.StatusOK,
		Header:      http.Header{},
		ContentType: TypeBin,
		Content:     f,
		ModTime:     st.ModTime(),
	}
	r.SetHeader("Content-Disposition", contentDisposition(filename))
	return r
}

// downloadNotFound 是 Download 的 404 降级响应。
func downloadNotFound(filePath string) *Response {
	return &Response{
		Status:      http.StatusNotFound,
		Header:      http.Header{},
		Body:        []byte("文件不存在: " + filepath.Base(filePath)),
		ContentType: TypeText,
	}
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
//	io.Reader            → 流式透传（不读进内存，见 Response.Content）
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

	case *template.HTML:
		// 指针形态同样直出——文档承诺过的契约，缺了会静默落进 JSON 分支
		if x == nil {
			return NoContent(), nil
		}
		return HTML(string(*x)), nil

	case []byte:
		return &Response{Status: http.StatusOK, Header: http.Header{}, Body: x, ContentType: TypeBin}, nil

	case io.Reader:
		// 流式透传：不读进内存。可 Seek 的源（os.File、strings.Reader）
		// 在请求链路里还会升级为 ServeContent 获得 Range 支持。
		return &Response{Status: http.StatusOK, Header: http.Header{}, Content: x, ContentType: TypeBin}, nil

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
