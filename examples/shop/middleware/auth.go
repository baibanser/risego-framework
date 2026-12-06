// Package middleware 存放应用自己的中间件。
package middleware

import (
	rise "github.com/baibanser/risego-framework"

	adminctl "github.com/baibanser/risego-framework/examples/shop/app/admin/controller"
)

// RequireAdmin 要求已登录，否则跳到登录页。
//
// 中间件签名：func(c *rise.Context, next rise.Next) error
// next() 才会执行后续 handler；返回错误则中断（交给统一错误渲染）。
func RequireAdmin(c *rise.Context, next rise.Next) error {
	if c.Session().Get(adminctl.SessionKey) == nil {
		// 跳转是正常流程，不该走错误渲染：直接写响应，再告诉框架「别写了」
		if err := c.Redirect("/admin/login").WriteTo(c.Writer); err != nil {
			return err
		}
		return c.Abort()
	}
	return next()
}
