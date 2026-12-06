// Package controller 是商店后台。
package controller

import (
	"crypto/subtle"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/orm"
	"github.com/baibanser/risego-framework/validate"

	"github.com/baibanser/risego-framework/examples/shop/app/shop/model"
)

// SessionKey 是会话里存管理员 ID 的键。
const SessionKey = "admin_id"

// Auth 登录与登出。
type Auth struct{}

// NewAuth 构造控制器。
func NewAuth() *Auth { return &Auth{} }

// LoginPage 登录表单。
func (c *Auth) LoginPage(ctx *rise.Context) (any, error) {
	if uid := ctx.Session().Get(SessionKey); uid != nil {
		return ctx.Redirect("/admin/orders"), nil
	}
	return ctx.View("admin/login", map[string]any{"title": "后台登录"})
}

// Login 校验账号密码并写入会话。
//
// 示例用固定账号（admin/admin123）。真实项目请用 bcrypt 或 argon2，
// 并且不要在示例里教人存明文。
func (c *Auth) Login(ctx *rise.Context) (any, error) {
	var req struct {
		Username string `form:"username"`
		Password string `form:"password"`
	}
	if err := ctx.Bind(&req); err != nil {
		return nil, rise.Abort(422, err.Error())
	}

	v := validate.New(map[string]any{
		"username": "require|max:50",
		"password": "require|min:6",
	}).Label("username", "账号").Label("password", "密码").
		Scene("login", "username", "password")

	if err := v.Check(ctx.All(), "login"); err != nil {
		return nil, rise.Abort(422, err.Error())
	}

	conn, err := ctx.DB()
	if err != nil {
		return nil, rise.Abort(503, "数据库不可用: "+err.Error())
	}

	u, err := orm.Of[model.AdminUser](conn).Where("username", req.Username).Find()
	if err != nil {
		return nil, err
	}

	// 账号不存在与密码错误给同一个提示，避免枚举出有效账号
	if u == nil || subtle.ConstantTimeCompare([]byte(u.Password), []byte(req.Password)) != 1 {
		return nil, rise.Abort(422, "账号或密码错误")
	}

	ctx.Session().Set(SessionKey, u.ID)
	ctx.Session().Set("admin_name", u.Name)

	return ctx.Redirect("/admin/orders"), nil
}

// Logout 退出。
func (c *Auth) Logout(ctx *rise.Context) (any, error) {
	ctx.Session().Destroy()
	return ctx.Redirect("/admin/login"), nil
}

// Orders 后台订单列表（受中间件保护）。
func (c *Auth) Orders(ctx *rise.Context) (any, error) {
	conn, err := ctx.DB()
	if err != nil {
		return nil, rise.Abort(503, "数据库不可用: "+err.Error())
	}

	cur := ctx.InputInt("page", 1)
	page, err := orm.Of[model.Order](conn).With("items").Order("id desc").Paginate(cur, 10)
	if err != nil {
		return nil, err
	}
	page.WithContext(ctx.URL.Path, ctx.URL.Query())

	list := make([]map[string]any, 0, len(page.Items))
	for _, o := range page.Items {
		m := o.ToMap()
		m["item_count"] = 0
		if v, ok := o.Relation("items"); ok {
			if items, ok := v.([]*model.OrderItem); ok {
				m["item_count"] = len(items)
			}
		}
		list = append(list, m)
	}

	name := ctx.Session().Get("admin_name")

	return ctx.View("admin/orders", map[string]any{
		"title": "订单管理",
		"list":  list,
		"page":  page,
		"name":  name,
	})
}
