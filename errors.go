package rise

import "fmt"

// HttpError 是一次可映射为 HTTP 响应的业务/框架错误。
// 对应 ThinkPHP 的 abort() / HttpException。
type HttpError struct {
	Code int
	Msg  string
	Err  error
}

func (e *HttpError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %v", e.Msg, e.Err)
	}
	if e.Msg == "" {
		return fmt.Sprintf("http error %d", e.Code)
	}
	return e.Msg
}

func (e *HttpError) Unwrap() error { return e.Err }

// Abort 构造一个带状态码的错误，交给统一异常处理器。
//
//	rise.Abort(404, "用户不存在")
func Abort(code int, msg ...any) error {
	m := ""
	if len(msg) > 0 {
		m = fmt.Sprint(msg[0])
	}
	return &HttpError{Code: code, Msg: m}
}
