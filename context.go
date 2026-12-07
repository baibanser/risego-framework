package rise

import (
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"math"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/baibanser/risego-framework/cache"
	"github.com/baibanser/risego-framework/config"
	"github.com/baibanser/risego-framework/db/pgx"
	"github.com/baibanser/risego-framework/event"
	"github.com/baibanser/risego-framework/http/binding"
	"github.com/baibanser/risego-framework/http/cookie"
	"github.com/baibanser/risego-framework/http/upload"
	"github.com/baibanser/risego-framework/internal/token"
	"github.com/baibanser/risego-framework/lang"
	"github.com/baibanser/risego-framework/log"
	"github.com/baibanser/risego-framework/session"
	"github.com/baibanser/risego-framework/validate"
)

// Handler 是控制器方法与路由闭包的统一签名。
// 返回 (any, error)：any 交给 Negotiate 协商，error 交给统一异常处理器。
type Handler func(c *Context) (any, error)

// Next 是中间件的后续链路。
type Next func() error

// Middleware 是中间件签名：可以返回 error，由框架统一转成响应。
type Middleware func(c *Context, next Next) error

// Context 是请求上下文，替代 ThinkPHP 的 $this->request 与 Request 门面。
//
// 一次请求一个实例，从 sync.Pool 取用，请求结束归还。
// 它是唯一持有请求级状态的对象——这是并发安全的前提。
type Context struct {
	*http.Request
	Writer http.ResponseWriter

	app       *App              // 所属应用，供 c.Config()/c.Log() 使用
	session   *session.Session  // 惰性加载的会话
	routeVars map[string]string // 路由变量（最高优先级）
	values    map[string]any    // 请求级共享数据（中间件传值）

	once     sync.Once
	query    url.Values
	body     map[string]any
	fileErr  error
	merged   map[string]any    // All() 的合并缓存（SetRouteVars 时失效）
	flushers []ResponseFlusher // 响应收尾钩子（OnResponseFlush 注册）
}

// NewContext 构造一个请求上下文。
func NewContext(w http.ResponseWriter, r *http.Request) *Context {
	return &Context{Request: r, Writer: w}
}

// reset 在复用前清空所有请求级状态，防止跨请求泄漏。
func (c *Context) reset(w http.ResponseWriter, r *http.Request) {
	c.Request = r
	c.Writer = w
	c.app = nil
	c.session = nil
	c.routeVars = nil
	c.values = nil
	c.flushers = c.flushers[:0] // 钩子已在 serve 的 defer 里跑完，仅复用底层数组
	c.once = sync.Once{}
	c.query = nil
	c.body = nil
	c.fileErr = nil
	c.merged = nil
}

func (c *Context) initParams() {
	c.once.Do(func() {
		c.query = c.URL.Query()
		c.body = map[string]any{}

		ct, _, _ := mime.ParseMediaType(c.Header.Get("Content-Type"))
		switch {
		case ct == "application/json":
			limit := int64(8 << 20)
			if c.app != nil {
				limit = int64(c.app.Config().Int("app.max_body_bytes", 8<<20))
			}
			// 多读 1 字节探测截断：LimitReader 静默截断会让
			// Unmarshal 偶然成功而内容悄悄丢失。
			raw, err := io.ReadAll(io.LimitReader(c.Body, limit+1))
			if err != nil {
				c.fileErr = err
				return
			}
			if int64(len(raw)) > limit {
				c.fileErr = fmt.Errorf("请求体超过大小上限 %d 字节（app.max_body_bytes）", limit)
				return
			}
			if len(raw) == 0 {
				return
			}
			if err := json.Unmarshal(raw, &c.body); err != nil {
				c.fileErr = err
			}
		case ct == "application/x-www-form-urlencoded" || ct == "multipart/form-data":
			if err := c.ParseForm(); err != nil {
				c.fileErr = err
				return
			}
			for k, vs := range c.PostForm {
				if len(vs) > 0 {
					c.body[k] = vs[len(vs)-1]
				}
			}
		}
	})
}

// DB 是 c.App().DB() 的快捷方式。
func (c *Context) DB() (*pgx.Conn, error) {
	if c.app == nil {
		return nil, fmt.Errorf("rise: context is not bound to an application")
	}
	return c.app.DB()
}

// App 返回所属应用实例。
func (c *Context) App() *App { return c.app }

// View 渲染模板（对应 ThinkPHP 的 $this->fetch()）。
//
//	name 是相对 view 目录的模板名，可省略扩展名：
//	    c.View("index/index", data)
//
// 返回值已经是安全的 HTML，直接 return 即可，不会被再次转义。
//
// data 是 map[string]any 时自动注入 __token__（CSRF 令牌，供 {token}
// 标签输出）：令牌不存在则生成——这是 TP 的语义（token() 按需生成），
// 也是「忘了挂 csrf 中间件」的显式信号缺失时的兜底：验证器 token
// 规则只依赖会话令牌，不依赖中间件。
func (c *Context) View(name string, data any) (template.HTML, error) {
	if c.app == nil {
		return "", fmt.Errorf("rise: context is not bound to an application")
	}
	if m, ok := data.(map[string]any); ok && c.Request != nil {
		m[token.FieldName] = c.sessionToken()
	}
	return c.app.View().Render(name, data)
}

// sessionToken 取（或惰性生成）当前会话的 CSRF 令牌。
//
// 与 http/csrf.Token 的逻辑一致但独立实现——csrf 包 import 根包，
// 根包不能反向 import 它，原语在 internal/token 里共享。
func (c *Context) sessionToken() string {
	s := c.Session()
	if s == nil {
		return ""
	}
	if tok, ok := s.Get(token.FieldName).(string); ok && tok != "" {
		return tok
	}
	tok := token.Generate()
	s.Set(token.FieldName, tok)
	return tok
}

// Cache 返回缓存驱动。
func (c *Context) Cache() cache.Store {
	if c.app == nil {
		return cache.Default()
	}
	return c.app.Cache()
}

// CookieJar 返回签名 Cookie 读写器（高级用法：需要自定义选项的批量操作）。
// jar 由 Boot 按 app.key 与 cookie.* 配置构建；未配置密钥时不签名。
func (c *Context) CookieJar() *cookie.Jar {
	if c.app == nil {
		return cookie.New(cookie.Options{})
	}
	return c.app.CookieJar()
}

// Cookie 读取并验签一个 Cookie（对应 TP 的 cookie('name')）。
//
// 返回 (值, 是否可信)：不存在或验签失败都是 ok=false——调用方不需要
// 自己判断签名。未配置 app.key 时返回未签名的原值。
func (c *Context) Cookie(name string) (string, bool) {
	return c.CookieJar().Get(c.Request, name)
}

// SetCookie 签名写入一个 Cookie（对应 TP 的 cookie('name', value)）。
//
//	c.SetCookie("theme", "dark", cookie.MaxAge(30*24*time.Hour))
//	持久化 10 年：c.CookieJar().Forever(c.Writer, "rem_uid", "42")
func (c *Context) SetCookie(name, value string, opts ...cookie.Option) {
	c.CookieJar().Value(c.Writer, name, value, opts...)
}

// DeleteCookie 删除一个 Cookie（对应 TP 的 cookie('name', null)）。
func (c *Context) DeleteCookie(name string) {
	c.CookieJar().Delete(c.Writer, name)
}

// Session 返回当前会话，首次调用时从 Cookie 加载（对应 ThinkPHP 的 session()）。
//
//	s := c.Session()
//	s.Set("uid", 1)
//	uid := s.Get("uid")
//
// 会话在响应写出之前自动落盘并同步 Cookie，无需手动 Save。
//
// 池外构造（NewContext 未绑 App）时退回进程内默认管理器——与
// Cache()/Config() 的 Default 兜底同款，不再 nil panic（审查 T2-C1）。
func (c *Context) Session() *session.Session {
	if c.session != nil {
		return c.session
	}
	if c.Request == nil {
		return nil
	}

	var m *session.Manager
	if c.app != nil {
		m = c.app.Sessions()
	} else {
		m = defaultSessions()
	}
	ctx := c.Request.Context()

	var id string
	if ck, err := c.Request.Cookie(m.CookieName()); err == nil {
		id = ck.Value
	}

	s, err := m.Load(ctx, id)
	if err != nil {
		c.Log().Error("session load failed", "err", err)
		s = m.New()
	}

	c.session = s
	return s
}

// defaultSessions 是池外 Context 的兜底会话管理器（进程内存储）。
var defaultSession atomic.Pointer[session.Manager]

func defaultSessions() *session.Manager {
	if m := defaultSession.Load(); m != nil {
		return m
	}
	m := session.NewManager(session.NewMemory())
	if defaultSession.CompareAndSwap(nil, m) {
		return m
	}
	return defaultSession.Load()
}

// Lang 返回多语言翻译器，并按 Accept-Language 自动选语言。
//
// 语言协商只影响本次调用返回的翻译器视图，不改动应用级默认值——
// 多请求并发时修改全局语言会让不同请求互相串语言。
func (c *Context) Lang() *lang.Translator {
	if c.app == nil {
		return lang.Default()
	}
	tr := c.app.Lang()
	if al := c.GetHeader("Accept-Language"); al != "" {
		if picked := tr.Negotiate(al); picked != tr.Locale() {
			return tr.Clone(picked)
		}
	}
	return tr
}

// T 是 Lang().Get 的简写，控制器里最常用。
//
//	c.T("user.welcome", map[string]any{"name": "张三"})
func (c *Context) T(key string, vars ...map[string]any) string {
	return c.Lang().Get(key, vars...)
}

// Events 返回事件总线（对应 ThinkPHP 的 Hook::listen）。
func (c *Context) Events() *event.Bus {
	if c.app == nil {
		return event.New()
	}
	return c.app.Events()
}

// Config 是 c.App().Config() 的快捷方式。
func (c *Context) Config() *config.Config {
	if c.app == nil {
		return config.Default()
	}
	return c.app.Config()
}

// Log 是 c.App().Log() 的快捷方式。
func (c *Context) Log() *log.Logger {
	if c.app == nil {
		return log.Default()
	}
	return c.app.Log()
}

// File 取上传文件（对应 ThinkPHP 的 $request->file()）。
func (c *Context) File(field string) (*upload.File, error) {
	return upload.ParseFrom(c.Request, field, upload.DefaultMaxMemory)
}

// Bind 把请求参数绑定到结构体（对应 ThinkPHP 的 $request->param() 批量取值）。
//
//	type CreateUser struct {
//	    Name string `form:"name"`
//	    Age  int    `form:"age"`
//	}
//	var req CreateUser
//	if err := c.Bind(&req); err != nil { ... }
func (c *Context) Bind(dest any) error {
	return binding.Struct(c.All(), dest)
}

// SetRouteVars 由路由层调用，注入路径变量。
func (c *Context) SetRouteVars(vars map[string]string) {
	c.routeVars = vars
	c.merged = nil // 路由变量变化时失效合并缓存
}

// Param 取路由变量（对应 ThinkPHP 的 $request->route()）。
func (c *Context) Param(name string) string {
	if c.routeVars == nil {
		return ""
	}
	return c.routeVars[name]
}

// Module 返回当前模块（对应 ThinkPHP 的 request()->module()）。
//
// 只在走多模块自动解析时有值；显式注册的路由返回空串。
func (c *Context) Module() string { return c.Param("module") }

// Controller 返回当前控制器名（对应 request()->controller()）。
func (c *Context) Controller() string { return c.Param("controller") }

// Action 返回当前操作名（对应 request()->action()）。
func (c *Context) Action() string { return c.Param("action") }

// Query 取 URL 查询参数。
func (c *Context) Query(key string, def ...string) string {
	c.initParams()
	if vs, ok := c.query[key]; ok && len(vs) > 0 {
		return vs[0]
	}
	if len(def) > 0 {
		return def[0]
	}
	return ""
}

// Post 取请求体参数。
func (c *Context) Post(key string, def ...any) any {
	c.initParams()
	if v, ok := c.body[key]; ok {
		return v
	}
	if len(def) > 0 {
		return def[0]
	}
	return nil
}

// All 返回合并后的全部参数，优先级与 ThinkPHP 一致：
//
//	路径变量 < URL 查询 < 请求体 < 路由变量
//
// 结果按请求缓存（一次合并，全请求复用）。调用方不得修改返回的 map——
// 需要改写请求数据时用 SetValue 或自己的局部副本。
func (c *Context) All() map[string]any {
	c.initParams()
	if c.merged != nil {
		return c.merged
	}
	out := make(map[string]any, len(c.query)+len(c.body)+len(c.routeVars))
	for k, vs := range c.query {
		if len(vs) > 0 {
			out[k] = vs[0]
		}
	}
	for k, v := range c.body {
		out[k] = v
	}
	for k, v := range c.routeVars {
		out[k] = v
	}
	c.merged = out
	return out
}

// Input 对应 ThinkPHP 的 input()：按优先级取任意来源的参数。
//
//	c.Input("id")        // 拿不到返回 nil
//	c.Input("page", 1)   // 带默认值
func (c *Context) Input(key string, def ...any) any {
	if v, ok := c.All()[key]; ok {
		return v
	}
	if len(def) > 0 {
		return def[0]
	}
	return nil
}

// InputString 是 Input 的字符串快捷方式。
func (c *Context) InputString(key string, def ...string) string {
	if v, ok := c.All()[key]; ok {
		return toStr(v)
	}
	if len(def) > 0 {
		return def[0]
	}
	return ""
}

// InputInt 是 Input 的整数快捷方式。
func (c *Context) InputInt(key string, def ...int) int {
	if v, ok := c.All()[key]; ok {
		switch n := v.(type) {
		case float64:
			return int(n)
		case int:
			return n
		case int64:
			return int(n)
		case string:
			// strconv 严格解析："12a" 不再截断成 12、溢出与负数
			// 都落回默认值——半解析出的数字比报错更隐蔽。
			parsed, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
			if err != nil {
				break
			}
			if parsed < math.MinInt32 || parsed > math.MaxInt32 {
				break
			}
			return int(parsed)
		}
	}
	if len(def) > 0 {
		return def[0]
	}
	return 0
}

// SetValue 在请求级共享数据（中间件向下传值）。
//
// 不叫 Set/Get：ThinkPHP 的 $request->get() 是「取查询参数」，
// 而 c.Get() 取的是中间件存的值——两个语义撞在一起，几乎必然被误用。
func (c *Context) SetValue(key string, v any) {
	if c.values == nil {
		c.values = map[string]any{}
	}
	c.values[key] = v
}

// Value 读取请求级共享数据。
func (c *Context) Value(key string) (any, bool) {
	v, ok := c.values[key]
	return v, ok
}

// IsPost 判断是否 POST 请求。
func (c *Context) IsPost() bool { return c.Method == http.MethodPost }

// IsGet 判断是否 GET 请求。
func (c *Context) IsGet() bool { return c.Method == http.MethodGet }

// IsAjax 判断是否 AJAX 请求（对应 ThinkPHP 的 isAjax + _ajax 伪装）。
func (c *Context) IsAjax() bool {
	if c.Header.Get("X-Requested-With") == "XMLHttpRequest" {
		return true
	}
	return c.Query("_ajax") == "1"
}

// GetHeader 取请求头（http.Request 已有 Header 字段，方法与字段不能同名）。
func (c *Context) GetHeader(key string) string { return c.Header.Get(key) }

// IP 取客户端 IP。
//
// 默认只信 RemoteAddr——任何客户端都能伪造 X-Forwarded-For，
// 盲信它会污染限流、审计与封禁。配置 app.trusted_proxies（CIDR 列表）
// 后，仅当直连地址可信时才解析 XFF，并按「从右往左跳过可信跳、
// 取第一个不可信地址」的标准算法取客户端 IP。nginx 反代部署需要
// 把代理网段写进配置（docs/configuration.md 有示例）。
func (c *Context) IP() string {
	direct := c.directIP()
	if c.app == nil || len(c.app.trustedCIDRs) == 0 || !c.app.ipTrusted(direct) {
		return direct
	}

	xff := c.Header.Get("X-Forwarded-For")
	if xff == "" {
		return direct
	}
	parts := strings.Split(xff, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		h := strings.TrimSpace(parts[i])
		if h == "" {
			continue
		}
		// XFF 条目可能是 host:port 形态
		if host, _, err := net.SplitHostPort(h); err == nil {
			h = host
		}
		// 非 IP 内容没有「可信/不可信」之分：跳过继续向左，绝不原样返回。
		// 调用方会拿返回值做限流键、封禁名单与审计日志——攻击者可控的任意
		// 字符串（例如反代原样透传客户端 XFF 的配置下）会污染这三处。
		ip := net.ParseIP(h)
		if ip == nil {
			continue
		}
		if !c.app.ipTrusted(ip.String()) {
			return ip.String()
		}
	}
	return direct
}

func (c *Context) directIP() string {
	host, _, err := net.SplitHostPort(c.RemoteAddr)
	if err != nil {
		return c.RemoteAddr
	}
	return host
}

func (a *App) ipTrusted(ip string) bool {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil {
		return false
	}
	for _, n := range a.trustedCIDRs {
		if n.Contains(parsed) {
			return true
		}
	}
	return false
}

// JSON 直接返回 JSON 响应，用于需要指定状态码的场景。
//
//	return c.JSON(map[string]any{"ok": true}, 201), nil
//
// 只是返回数据时不必用它——handler 直接 return 数据就会自动协商成 JSON。
func (c *Context) JSON(v any, code ...int) *Response { return JSON(v, code...) }

// Text 返回纯文本响应（text/plain）。
func (c *Context) Text(s string) *Response { return Text(s) }

// Redirect 直接返回重定向。
func (c *Context) Redirect(url string, code ...int) *Response { return Redirect(url, code...) }

// Validate 用当前请求参数校验规则（对应 ThinkPHP 的 $this->validate()）。
//
// 数据取自 All()（query + body + 路由变量合并后的结果），因此表单提交
// 与 JSON 提交都适用，不必手动取参数：
//
//	if err := c.Validate(validate.Rules{
//	    "name": "require|max:25",
//	    "email": "require|email",
//	}); err != nil {
//	    return c.Error(err.Error())
//	}
//
// 也可通过第二个参数指定场景名。
//
// unique 规则需要查库，这里会自动注入当前应用的数据库连接；
// 应用未配置数据库时该规则会返回明确错误，而不是静默通过。
func (c *Context) Validate(rules validate.Rules, scene ...string) error {
	v := validate.New(rules)
	if conn, err := c.DB(); err == nil && conn != nil {
		v.UseDB(conn)
	}
	// 数据里带了 CSRF 字段就自动注入会话令牌作为校验基准——
	// 与 UseDB 的自动注入同理：让 token 规则开箱即用，而不是
	// 要求每个控制器手动 UseToken。
	if _, has := c.All()[token.FieldName]; has {
		v.UseToken(c.sessionToken())
	}
	return v.Check(c.All(), scene...)
}

// Abort 标记「响应已由我写出」，让框架停止后续处理。
//
// 用于中间件短路：
//
//	if c.Session().Get("uid") == nil {
//	    if err := c.Redirect("/login").WriteTo(c.Writer); err != nil {
//	        return err
//	    }
//	    return c.Abort()
//	}
//	return next()
func (c *Context) Abort() error { return ErrResponseWritten }

func toStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	case json.Number:
		return x.String()
	default:
		b, _ := json.Marshal(v)
		if len(b) > 0 && b[0] == '"' {
			var s string
			_ = json.Unmarshal(b, &s)
			return s
		}
		return string(b)
	}
}
