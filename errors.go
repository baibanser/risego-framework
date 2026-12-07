package rise

import (
	"errors"
	"fmt"
	"net/http"
)

// HttpError 是一次可映射为 HTTP 响应的业务/框架错误。
// 对应 ThinkPHP 的 abort() / HttpException。
type HttpError struct {
	Code int
	Msg  string
	Err  error
}

// Error 实现 error 接口。有 Err 时一并拼上，便于日志里看到根因。
func (e *HttpError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %v", e.Msg, e.Err)
	}
	if e.Msg == "" {
		return fmt.Sprintf("http error %d", e.Code)
	}
	return e.Msg
}

// Unwrap 支持 errors.Is / errors.As 沿着 Err 继续查找。
func (e *HttpError) Unwrap() error { return e.Err }

// ErrResponseWritten 表示响应已经由 handler 或中间件直接写出，框架不应再输出。
//
// 中间件里手写响应（重定向、直接返回片段）后必须返回它——通过 c.Abort() 获取。
// 否则框架会再写一次，net/http 报 "superfluous WriteHeader"。
var ErrResponseWritten = errors.New("rise: response already written")

// StatusOf 把 error 映射为 HTTP 状态码与消息。
// 非 HttpError 一律视为 500，避免把内部错误细节泄漏给客户端。
func StatusOf(err error) (code int, msg string) {
	code = 500
	msg = "internal server error"

	var he *HttpError
	if errors.As(err, &he) {
		code = he.Code
		if he.Msg != "" {
			msg = he.Msg
		} else {
			msg = http.StatusText(code)
		}
	}
	return code, msg
}

// Abort 构造一个带状态码的错误，交给统一异常处理器。
//
//	rise.Abort(404, "用户不存在")
//
// msg 支持多参数拼接（fmt.Sprint 语义）——此前只取第一个参数，
// Abort(404, "id=", 42) 会静默丢掉 42（审查 T2-A1）。
func Abort(code int, msg ...any) error {
	m := ""
	if len(msg) > 0 {
		m = fmt.Sprint(msg...)
	}
	return &HttpError{Code: code, Msg: m}
}
