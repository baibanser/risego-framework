// Package csrf 提供 CSRF 表单令牌防护（对应 ThinkPHP 的 token 机制）。
//
//	app.Use(csrf.Middleware())
//
//	// 模板里输出隐藏域（c.View 会自动把令牌塞进模板数据）：
//	//	{token}
//	//
//	// Ajax 场景跳过表单，直接带请求头：
//	//	X-CSRF-Token: <令牌>
//
// 与 ThinkPHP 的两处刻意差异：
//
//  1. 令牌在会话内保持稳定（Django 的做法），而不是 TP 5.1 那样每次
//     buildToken 都重建——TP 的行为会让并开的多个标签页互相踢掉令牌，
//     第二个提交的表单永远验证失败。需要轮换时显式调 Refresh（登录、
//     改密码这类身份变化点是标准时机）。
//  2. 除了验证器 token 规则，还提供全站中间件——TP 需要在每个表单
//     控制器里记得调 checkToken，漏一个就是漏洞；中间件默认全部
//     非幂等请求都验，写错路径只会误伤（看得见），漏防护不会。
//
// 令牌的生成与比较原语在 internal/token（csrf 与 Context 共用，
// 避免 csrf ↔ rise 循环依赖）。
package csrf

import (
	"net/http"

	"github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/internal/token"
)

// FieldName 是 CSRF 令牌的表单字段名与会话键名（TP 默认值），
// 重新导出自 internal/token，方便调用方不穿透 internal 引用。
const FieldName = token.FieldName

// HeaderName 是 Ajax/JSON 请求携带令牌的请求头（X-CSRF-Token）。
const HeaderName = "X-CSRF-Token"

// safeMethods 是不需要验证令牌的方法：幂等请求不该有副作用，
// 验证它们只会造成误伤。
var safeMethods = map[string]bool{
	http.MethodGet: true, http.MethodHead: true,
	http.MethodOptions: true, http.MethodTrace: true,
}

// Token 取当前会话的令牌，不存在则生成。
//
// 生成是惰性的：纯 API 站点不用表单，就永远不会为生成令牌付出
// 会话写入的代价。
func Token(c *rise.Context) string {
	s := c.Session()
	if s == nil {
		return ""
	}
	if tok, ok := s.Get(FieldName).(string); ok && tok != "" {
		return tok
	}
	tok := token.Generate()
	s.Set(FieldName, tok)
	return tok
}

// Refresh 强制轮换令牌（登录成功、改密码后调用——身份变化点上的
// 标准做法，防止会话固定攻击沿用旧令牌）。
func Refresh(c *rise.Context) string {
	tok := token.Generate()
	if s := c.Session(); s != nil {
		s.Set(FieldName, tok)
	}
	return tok
}

// Verify 校验令牌（常量时间比较，防时序侧信道）。
func Verify(expected, got string) bool {
	return token.Equal(expected, got)
}

// Middleware 返回 CSRF 防护中间件。
//
//	安全方法（GET/HEAD/OPTIONS/TRACE）：只保证令牌存在（惰性生成），
//	    不做校验。
//	非安全方法（POST/PUT/PATCH/DELETE）：从表单 __token__ 或请求头
//	    X-CSRF-Token 取令牌校验，失败写 403 并短路（c.Abort 通道，
//	    与框架的响应写出机制兼容——缓冲模式与 trace 面板都正常）。
//	校验成功不轮换令牌：会话稳定令牌支持多标签页并行提交；
//	    需要轮换的时机（登录等）在 handler 里显式调 Refresh。
func Middleware() rise.Middleware {
	return func(c *rise.Context, next rise.Next) error {
		if safeMethods[c.Method] {
			Token(c) // 惰性确保存在，给 {token} 输出用
			return next()
		}

		if !Verify(Token(c), formToken(c)) {
			return deny(c)
		}
		return next()
	}
}

// formToken 依次从表单字段与请求头取令牌。
//
// 表单优先：浏览器表单提交走这里；Ajax/JSON 请求没有表单编码体，
// 走请求头。两处都没有就是空串，交给 Verify 判负。
func formToken(c *rise.Context) string {
	if v := c.Post(FieldName); v != nil {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	return c.Request.Header.Get(HeaderName)
}

// deny 写 403 并短路后续处理。
//
// 走 c.Abort()（ErrResponseWritten）而不是返回普通 error：
// 返回 error 会被框架当成 500 渲染错误页——CSRF 失败是客户端问题，
// 语义上是 403，且不应暴露框架错误页的堆栈信息。
func deny(c *rise.Context) error {
	if err := rise.JSON(map[string]any{
		"code": http.StatusForbidden,
		"msg":  "CSRF token invalid or missing",
	}, http.StatusForbidden).WriteTo(c.Writer); err != nil {
		return err
	}
	return c.Abort()
}
