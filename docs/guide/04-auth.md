# 4. 登录与中间件

> 目标：会话怎么用、中间件怎么短路、错误该长什么样。

## 4.1 会话

```go
s := ctx.Session()
s.Set("admin_id", u.ID)
id := s.Get("admin_id")        // 返回 any，未设置时为 nil
s.Destroy()                     // 删服务端数据 + 下发失效 Cookie
```

服务端存储（memory / file / redis，配置里换），客户端只有一个 32 位十六进制随机 ID，Cookie 强制 `HttpOnly`。

**不需要手动 Save。** 框架在写响应体之前自动落盘并同步 Cookie——`Set-Cookie` 只有在 `WriteHeader` 之前设置才生效，这个顺序必须由框架保证。

```yaml
# config/session.yaml
session:
  driver: file          # memory | file | redis
  dir: runtime/session
  ttl: 2h
  cookie: SHOP_SID
  secure: false         # HTTPS 环境改成 true
```

### 签名 Cookie（防篡改）

会话 Cookie 由框架管理；业务上需要自己种 Cookie 时（「记住主题」「记住搜索条件」），
用签名 Cookie——值带 HMAC 校验，客户端改动整块作废：

```go
c.SetCookie("theme", "dark", cookie.MaxAge(30*24*time.Hour))

v, ok := c.Cookie("theme")   // ok=false 表示不存在或校验失败
c.DeleteCookie("theme")
```

签名密钥是 `app.key`（环境变量 `APP_KEY` 兜底），`openssl rand -base64 32` 生成。
不足 32 字节启动直接失败；**不配置则 Cookie 不签名并启动告警**——生产环境必须配。
路径/域名等默认值在 `config/app.yaml` 的 `cookie.*` 段调整。


## 4.2 中间件签名

```go
func RequireAdmin(c *rise.Context, next rise.Next) error {
	if c.Session().Get(adminctl.SessionKey) == nil {
		if err := c.Redirect("/admin/login").WriteTo(c.Writer); err != nil {
			return err
		}
		return c.Abort()        // ← 关键：告诉框架「我已经写完了」
	}
	return next()                // 继续后续中间件与 handler
}
```

三件事：

1. **`next()` 才会执行后面的链**。不调用就是短路。
2. **自己写响应后必须 `return c.Abort()`**。否则框架会再写一次，`net/http` 报 `superfluous WriteHeader`——页面看起来正常，日志里刷满错误。
3. **`return err` 走错误渲染**。跳转不是错误，所以用 `Abort()`。

注册：

```go
app.Group("/admin", func(g *rise.Group) {
	g.Use(middleware.RequireAdmin)
	g.Get("/orders", auth.Orders)
})
```

`/admin/login` 在分组**外面**，否则未登录的用户会被跳到登录页，然后又跳到登录页。

## 4.3 会话的键名集中定义

```go
// app/admin/controller/auth.go
const SessionKey = "admin_id"
```

中间件和控制器都引用这个常量。散在各处写 `"admin_id"` 字符串，改一次要全局搜索，还容易漏。

## 4.4 登录：两个细节

```go
u, err := orm.Of[model.AdminUser](conn).Where("username", req.Username).Find()

// 账号不存在与密码错误给同一句提示
if u == nil || subtle.ConstantTimeCompare([]byte(u.Password), []byte(req.Password)) != 1 {
	return nil, rise.Abort(422, "账号或密码错误")
}
```

**① 不要区分「账号不存在」和「密码错误」。** 分开提示等于提供一个账号枚举接口。

**② `subtle.ConstantTimeCompare` 比较密码**，避免通过响应时间推断出前几位正确。

> 示例用明文密码是为了能一眼看懂流程。**真实项目必须存 bcrypt / argon2 哈希**，登录时用 `bcrypt.CompareHashAndPassword`。这个示例在 `model` 里也写了同样的提醒。

## 4.5 错误页长什么样

同一份错误在不同环境下输出不同：

| 环境 | 输出 |
|---|---|
| `app.debug: true` | HTML 页面：状态码、消息、堆栈、请求信息 |
| `app.debug: false` | JSON `{"code":500,"msg":"internal server error"}` |
| AJAX（`X-Requested-With: XMLHttpRequest`） | 永远 JSON，即使调试模式 |

生产环境默认关闭调试页——这是 `Boot()` 里检查的：`app.env: production` 时配置里写 `debug: true` 会直接拒绝启动。唯一例外是显式 `rise.WithDebug(true)`：它用于生产临时排查，会放行并打 Warn 留痕，排查完应移除。

**HTTP 状态码一定是真的。** 404 就是 404，不是 200 带一段「未找到」的 JSON。前端、监控、CDN 缓存都依赖状态码。

## 4.6 表单校验

```go
v := validate.New(map[string]any{
	"username": "require|max:50",
	"password": "require|min:6",
}).Label("username", "账号").Label("password", "密码").
	Scene("login", "username", "password")       // ← 固定校验顺序

if err := v.Check(ctx.All(), "login"); err != nil {
	return nil, rise.Abort(422, err.Error())      // "账号不能为空"
}
```

规则字符串和 ThinkPHP 一致。**`Scene` 是用来固定顺序的**——`Rules` 是 map，默认顺序由字段名的字典序决定，用户填错三个字段时看到的提示可能是「邮箱」而不是「用户名」。

校验失败返回 **422**，不是 400。400 是「请求本身畸形」，422 是「格式对但内容不合法」，后者才是表单校验。

## 4.7 还没做的

框架目前没有内置：

- **限流**。登录接口应该加，否则可以被暴力破解。
- **权限（不只是认证）**。`RequireAdmin` 只判断「登录了吗」，不判断「能不能看这个订单」。

CSRF 已经内置（`http/csrf` 包）：`app.Use(csrf.Middleware())` 全站校验非幂等请求，
模板里 `{token}` 自动输出隐藏域，Ajax 走 `X-CSRF-Token` 请求头。
令牌在会话内保持稳定（Django 做法），轮换时机用 `csrf.Refresh` 显式控制。

这三样都不难写，但需要按业务定制，框架给一个半成品反而不好用。真要做的时候：

```go
func RateLimit(c *rise.Context, next rise.Next) error {
	key := "rate:" + c.IP()
	n, _ := c.Cache().Increment(c.Context(), key, 1)
	if n == 1 {
		_ = c.Cache().Set(c.Context(), key, n, time.Minute)
	}
	if n > 60 {
		return rise.Abort(429, "请求太频繁")
	}
	return next()
}
```

## 4.8 检查清单

- [ ] 密码存的是哈希，不是明文
- [ ] 登录失败不区分「账号不存在」与「密码错误」
- [ ] 中间件自己写响应后 `return c.Abort()`
- [ ] 登录页在保护范围之外
- [ ] 生产环境 `app.env: production`（强制关调试页）
- [ ] 登录接口有限流（框架不内置，自己加）
- [ ] 表单有 CSRF token（框架不内置，自己加）

---

回到 [指南索引](README.md) · 逐条对照看 [迁移指南](../migration-guide.md)
