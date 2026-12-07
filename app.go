package rise

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/baibanser/risego-framework/cache"
	"github.com/baibanser/risego-framework/config"
	"github.com/baibanser/risego-framework/container"
	"github.com/baibanser/risego-framework/db/instrument"
	"github.com/baibanser/risego-framework/db/pgx"
	"github.com/baibanser/risego-framework/event"
	"github.com/baibanser/risego-framework/http/cookie"
	"github.com/baibanser/risego-framework/internal/radix"
	"github.com/baibanser/risego-framework/lang"
	"github.com/baibanser/risego-framework/log"
	"github.com/baibanser/risego-framework/session"
	"github.com/baibanser/risego-framework/view/thinktpl"
)

// ErrorRenderer 把 error 渲染成响应（对应 ThinkPHP 的 exception_handle）。
// 应用可实现它来统一错误输出格式；exception 包提供了带调试页的实现。
type ErrorRenderer interface {
	Render(c *Context, err error)
}

// App 是进程级单例：持有路由表、中间件栈、配置、容器与日志。
// 它本身就是一个 http.Handler，可以被任何标准库生态包裹。
type App struct {
	tree *radix.Tree
	mw   []Middleware
	miss Handler

	routes []RouteInfo
	names  map[string]int
	alias  map[string]string // 路由别名：alias → target

	// aliasBySegs 是注册期预编译的参数化别名（P2 红线：魔术只在启动期）。
	// 请求期按段数取桶、逐段比对，不再对每条别名重新 strings.Split。
	aliasBySegs map[int][]compiledAlias

	// trustedCIDRs 是 Boot 时解析的可信代理网段（app.trusted_proxies）。
	// 只有直连地址落在可信网段内才解析 X-Forwarded-For。
	trustedCIDRs []*net.IPNet

	cfg   *config.Config
	box   *container.Container
	log   *log.Logger
	errs  ErrorRenderer
	debug bool

	booted atomic.Bool
	pool   sync.Pool

	dbOnce sync.Once
	dbConn *pgx.Conn
	dbErr  error

	cacheOnce sync.Once
	cache     cache.Store

	sessionOnce sync.Once
	sessions    *session.Manager

	viewOnce sync.Once
	viewEng  *thinktpl.Engine

	urlPolOnce sync.Once
	urlPol     urlPolicy

	domOnce sync.Once
	domMu   sync.Mutex
	domains map[string]*domainGroup
	domRoot string

	langOnce sync.Once
	langs    *lang.Translator

	evOnce sync.Once
	events *event.Bus

	cookieJar *cookie.Jar // 签名 Cookie 读写器（app.key 未配置时不签名）
}

// traceFactory 由 trace 包在 init 时注册（应用侧 blank import 启用）。
//
// 为什么是注册而不是 root 直接 import trace：trace 依赖 rise.Context，
// root 反向依赖会成环。这是 Go 生态的标准解法（同 database/sql 驱动注册）。
// traceFactory 用原子指针存放：注册发生在前（init 期的 blank import），
// Boot 读取在后，两者跨 goroutine 时裸变量会构成 data race。函数本身不可变，
// 因此存指针即可，无需锁。
var traceFactory atomic.Pointer[func(*config.Config) Middleware]

// RegisterTraceFactory 注册 trace 面板的构造工厂。由 trace 包在 init 期调用
// （应用侧 blank import 启用），业务代码不需要；Serve 开始后调用不保证生效。
// 工厂拿到配置树，自行决定面板细节（如 database.log_sql 是否驱动 SQL 原文显示）。
func RegisterTraceFactory(f func(*config.Config) Middleware) { traceFactory.Store(&f) }

// New 创建一个应用实例。
func New() *App {
	a := &App{
		tree:        radix.New(),
		box:         container.New(),
		names:       map[string]int{},
		alias:       map[string]string{},
		aliasBySegs: map[int][]compiledAlias{},
	}
	a.pool.New = func() any { return &Context{} }
	a.errs = &defaultErrors{app: a}
	return a
}

// Use 注册全局中间件，按注册顺序执行。
//
// 仅限注册期调用（Boot 之后、Run 之前）。Serve 开始后再 Use 会与请求处理
// 并发读写 a.mw，构成 data race——这里故意不加锁：注册期加锁只会给每个
// 请求都增加一次原子读，而"运行期改中间件链"本身就不是支持的用法。
func (a *App) Use(mw ...Middleware) { a.mw = append(a.mw, mw...) }

// Get 注册 GET 路由。
//
// 与其他注册期 API（Use/Alias/Miss/SetDebug/SetConfig）一样，只能在 Serve
// 开始前调用：路由表在请求期被并发读取，运行期注册构成 data race。
func (a *App) Get(path string, h Handler) *Route { return a.add(http.MethodGet, path, h) }

// Post 注册 POST 路由。
func (a *App) Post(path string, h Handler) *Route { return a.add(http.MethodPost, path, h) }

// Put 注册 PUT 路由。
func (a *App) Put(path string, h Handler) *Route { return a.add(http.MethodPut, path, h) }

// Delete 注册 DELETE 路由。
func (a *App) Delete(path string, h Handler) *Route { return a.add(http.MethodDelete, path, h) }

// Patch 注册 PATCH 路由。
func (a *App) Patch(path string, h Handler) *Route { return a.add(http.MethodPatch, path, h) }

// Any 注册不区分方法的路由。
func (a *App) Any(path string, h Handler) *Route { return a.add("*", path, h) }

func (a *App) add(method, path string, h Handler) *Route {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	a.tree.Add(method, path, h)
	// Y3：内核 tree.Add 对同 method+path 是覆盖语义，a.routes 若照常追加
	// 会产生「幻影路由」——Routes() 出现两条同路径记录、URL 按名反查命中
	// 歧义。这里改为原地更新已有条目（保留旧名：名字跟着路径走，重复
	// 注册后旧名仍能反查到新 handler）。
	for i := range a.routes {
		if a.routes[i].Method == method && a.routes[i].Path == path {
			a.routes[i] = RouteInfo{Method: method, Path: path, Name: a.routes[i].Name}
			return &Route{app: a, idx: i}
		}
	}
	a.routes = append(a.routes, RouteInfo{Method: method, Path: path})
	return &Route{app: a, idx: len(a.routes) - 1}
}

// Miss 注册未命中时的兜底处理器（仅注册期调用）。
func (a *App) Miss(h Handler) { a.miss = h }

// Handler 返回标准库 http.Handler。
func (a *App) Handler() http.Handler { return a }

// Config 返回配置实例。
func (a *App) Config() *config.Config {
	if a.cfg == nil {
		a.cfg = config.Default()
	}
	return a.cfg
}

// Container 返回服务容器。
func (a *App) Container() *container.Container { return a.box }

// Log 返回日志器。
func (a *App) Log() *log.Logger {
	if a.log == nil {
		a.log = log.Default()
	}
	return a.log
}

// SetDebug 设置调试模式（测试与脚本装配用）。仅注册期调用。
func (a *App) SetDebug(v bool) *App {
	a.debug = v
	return a
}

// SetConfig 直接注入配置（跳过 Boot 的文件加载）。仅注册期调用。
func (a *App) SetConfig(c *config.Config) *App {
	a.cfg = c
	a.box.Set("config", c)
	return a
}

// SetLogger 直接注入日志器。
func (a *App) SetLogger(l *log.Logger) *App {
	a.log = l
	a.box.Set("log", l)
	return a
}

// View 返回模板引擎。Boot 之前调用时使用默认的 view 目录。
func (a *App) View() *thinktpl.Engine {
	a.viewOnce.Do(func() {
		if a.viewEng == nil {
			a.viewEng = thinktpl.New(a.Config().String("view.dir", "view"))
		}
		// 未 Boot 就渲染模板（测试/极简场景）时也要能生成 {url}
		thinktpl.SetURLBuilder(func(name string, params map[string]any) string {
			return a.URL(name, params)
		})
	})
	return a.viewEng
}

// Cache 返回缓存驱动。Boot 之前调用时退回进程内内存缓存。
func (a *App) Cache() cache.Store {
	a.cacheOnce.Do(func() {
		if a.cache == nil {
			a.cache = cache.NewMemory()
		}
	})
	return a.cache
}

// Sessions 返回会话管理器。Boot 之前调用时退回内存存储。
func (a *App) Sessions() *session.Manager {
	a.sessionOnce.Do(func() {
		if a.sessions == nil {
			a.sessions = session.NewManager(session.NewMemory())
		}
	})
	return a.sessions
}

// Lang 返回多语言翻译器（对应 ThinkPHP 的 Lang 门面）。
//
// 语言包从 config 的 `lang.dir` 目录加载（默认 `lang`），
// 目录不存在时不报错——很多项目只有中文，不建 lang 目录完全正常。
func (a *App) Lang() *lang.Translator {
	a.langOnce.Do(func() {
		if a.langs == nil {
			a.langs = lang.New()
			dir := a.Config().String("lang.dir", "lang")
			if st, err := os.Stat(dir); err == nil && st.IsDir() {
				_ = a.langs.LoadDir(dir)
			}
			locale := a.Config().String("lang.default", "zh-cn")
			a.langs.SetLocale(locale).SetFallback(locale)
		}
	})
	return a.langs
}

// Events 返回事件总线（对应 ThinkPHP 的 Hook）。
func (a *App) Events() *event.Bus {
	a.evOnce.Do(func() {
		if a.events == nil {
			a.events = event.New()
		}
	})
	return a.events
}

// hasEvents 判断是否注册过任何事件监听器。
//
// 请求链路上的事件触发每次都做一次「有没有监听器」检查，
// 零监听器时完全跳过 Fire，不给常见路径增加成本。
func (a *App) hasEvents() bool {
	ev := a.events
	return ev != nil && ev.Len() > 0
}

// DB 返回数据库连接（首次调用时按配置建立连接池）。
//
// 延迟连接：Boot 不碰数据库，服务能在数据库短暂不可用时完成启动，
// 真正的连接错误在第一次使用数据库时暴露。
//
// 运行时方言边界（ADR-1）：本方法返回 *pgx.Conn，运行时执行层仅支持
// PostgreSQL。db.Grammar 的 MySQL 方言只是 SQL 生成层的实验实现，
// 不能通过配置切换运行时方言。
func (a *App) DB() (*pgx.Conn, error) {
	a.dbOnce.Do(func() {
		cfg := a.Config()
		dsn := cfg.String("database.dsn")
		if dsn == "" {
			host := cfg.String("database.host", "")
			if host == "" {
				a.dbErr = fmt.Errorf("rise: database.host is empty in config/database.yaml")
				return
			}
			dsn = pgx.DSN(
				host,
				cfg.Int("database.port", 5432),
				cfg.String("database.database", ""),
				cfg.String("database.username", "postgres"),
				cfg.String("database.password", ""),
				// 默认 disable 保持既有行为；生产跨网段连接强烈建议
				// require / verify-full（docs/configuration.md 有说明）。
				cfg.String("database.sslmode", "disable"),
			)
		}

		opts := pgx.Options{
			MaxConns:        int32(cfg.Int("database.pool.max", 20)),
			MinConns:        int32(cfg.Int("database.pool.min", 2)),
			MaxConnLifetime: cfg.Duration("database.pool.max_lifetime", 0),
			MaxConnIdleTime: cfg.Duration("database.pool.max_idle_time", 0),
			SearchPath:      cfg.String("database.schema"),
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		conn, err := pgx.Open(ctx, dsn, opts)
		a.dbErr = err
		if err != nil {
			return
		}

		// 慢 SQL 告警：默认 200ms 阈值（Web 请求的经验值）。
		// 配 database.slow_threshold: 0 可关闭慢日志——但观测钩子本身
		// 仍然安装：它还负责把每条 SQL 转发给请求 ctx 里的
		// instrument.Sink（trace 面板的 SQL 列表来源）。
		//
		// 钩子挂在驱动内部而不是包一层 Conn：App.DB() 返回 *pgx.Conn，
		// 调用方还要用 StartTrans 等驱动特有方法，包一层接口就取不到了。
		slow := cfg.Duration("database.slow_threshold", 200*time.Millisecond)
		conn.SetObserver(instrument.New(instrument.Options{
			SlowThreshold: slow,
			LogSQL:        cfg.Bool("database.log_sql", false),
			Logger:        a.Log(),
		}).Observe)

		a.dbConn = conn
		a.box.Set("db", a.dbConn)
	})
	return a.dbConn, a.dbErr
}

// IsDebug 报告是否处于调试模式。
func (a *App) IsDebug() bool { return a.debug }

// CookieJar 返回签名 Cookie 读写器（Boot 按 app.key 与 cookie.* 配置构建）。
func (a *App) CookieJar() *cookie.Jar { return a.cookieJar }

// SetErrorRenderer 覆盖错误渲染器。
func (a *App) SetErrorRenderer(r ErrorRenderer) {
	if r != nil {
		a.errs = r
	}
}

// writeTracker 记录响应是否已开写，供 panic 兜底判断「还能不能补 500 页」。
// 纯透传，不改变任何写出语义；Flush/Hijack 做条件转发，保住类型断言链。
type writeTracker struct {
	http.ResponseWriter
	wrote bool
}

func (t *writeTracker) WriteHeader(code int) {
	t.wrote = true
	t.ResponseWriter.WriteHeader(code)
}

func (t *writeTracker) Write(p []byte) (int, error) {
	t.wrote = true
	return t.ResponseWriter.Write(p)
}

func (t *writeTracker) Flush() {
	if f, ok := t.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (t *writeTracker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := t.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, errors.New("rise: underlying ResponseWriter does not support Hijack")
}

// Unwrap 暴露底层 writer，让 writeTracker 在被中间件再包裹后仍可查
// （http.ResponseController 约定；trace 的 responseRecorder 内嵌
// ResponseWriter 接口，内层的 Unwrap 会自动提升）。
func (t *writeTracker) Unwrap() http.ResponseWriter {
	return t.ResponseWriter
}

// writeTrackerOf 沿包装链找最底层的 writeTracker。
// 中间件（trace、reqcache…）替换 c.Writer 后，类型断言不再成立，
// 必须解包——否则 panic 兜底会把「未知 writer」一律当作「已开写」，
// 500 页根本不渲染，客户端只收到空 200。
func writeTrackerOf(w http.ResponseWriter) *writeTracker {
	for i := 0; i < 32 && w != nil; i++ { // 32 层上限防意外环
		if tw, ok := w.(*writeTracker); ok {
			return tw
		}
		u, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return nil
		}
		w = u.Unwrap()
	}
	return nil
}

// ServeHTTP 实现 http.Handler。
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c := a.pool.Get().(*Context)
	c.reset(w, r)
	c.app = a
	// 记录写出状态的透传包装：中间件再怎么替换 c.Writer，最底层
	// 的「是否已开写」永远可查（panic 兜底需要这个判断）。
	c.Writer = &writeTracker{ResponseWriter: w}
	defer func() {
		c.reset(nil, nil)
		a.pool.Put(c)
	}()

	// 先剥离伪静态后缀再匹配：/index/user/read.html 与 /index/user/read 等价。
	// 这一步必须在路由查找之前，否则带后缀的 URL 永远匹配不到。
	reqPath := a.normalizeRequestPath(r.URL.Path)
	// 中段空段路径（"//user"、"/user//list"）整体拒绝：
	// 空段会绕过 deny_module_list 的首段判定、让内核错路由，而多模块
	// 解析的 splitPath 又会折叠空段把它救回来——三层各自为政必出漏洞，
	// 唯一安全的做法是在入口统一拒绝。单个尾斜杠（"/user/"）不受影响。
	if strings.Contains(reqPath, "//") {
		c.SetRouteVars(nil)
		a.errs.Render(c, Abort(http.StatusNotFound, "route not found: "+c.URL.Path))
		return
	}
	// 路由别名在匹配前解析：别名对默认路由与域名路由都生效。
	reqPath = a.resolveAlias(reqPath)

	// deny_module_list 要在此之前生效：即便有人显式注册了
	// /common/xxx，也不应该能从 URL 访问到（TP 里 common 就是不可路由的）。
	if a.deniedByFirstSegment(reqPath) {
		c.SetRouteVars(nil)
		a.errs.Render(c, Abort(http.StatusNotFound, "module is not routable: "+reqPath))
		return
	}

	// 域名路由优先于路径：命中某个域名组时，只在该组里找路由。
	// 命令式地「不回退」是刻意的——域名路由的语义就是「这个域名提供这些接口」，
	// 回退会让未注册的路径意外落到另一个域名的 handler 上。
	if dg, pan, ok := a.matchDomain(r.Host); ok {
		dh, dvars, dm := a.matchInDomain(dg, r.Method, reqPath)
		if dm {
			dvars = applyDomainVars(dvars, pan)
			c.SetRouteVars(dvars)
			a.serve(c, w, r, dh)
			return
		}
		// 域名组内未命中：405 与 404 都按该组判定，不落回默认组。
		// 走 serve 让中间件链生效（trace 面板可见），
		// 并经 c.Writer 写出——直写 w 会绕过中间件替换的 Writer。
		if allowed := a.allowedInDomain(dg, reqPath); len(allowed) > 0 {
			resp := a.methodNotAllowed(r, allowed)
			a.serve(c, w, r, func(cc *Context) (any, error) {
				_ = resp.WriteTo(cc.Writer)
				return nil, nil
			})
			return
		}
		c.SetRouteVars(applyDomainVars(nil, pan))
		dh = a.miss
		if dh == nil {
			dh = func(c *Context) (any, error) {
				return nil, Abort(http.StatusNotFound, "route not found: "+c.URL.Path)
			}
		}
		a.serve(c, w, r, dh)
		return
	}

	hv, vars, matched := a.tree.Match(r.Method, reqPath)
	h, _ := hv.(Handler)

	if !matched || h == nil {
		// 路径存在但方法不对 → 405；路径不存在 → 404。
		// 同样经 serve + c.Writer 走中间件链（与 serve() 注释的意图一致）。
		if allowed := a.tree.Allowed(reqPath); len(allowed) > 0 {
			resp := a.methodNotAllowed(r, allowed)
			a.serve(c, w, r, func(cc *Context) (any, error) {
				_ = resp.WriteTo(cc.Writer)
				return nil, nil
			})
			return
		}
		// 显式路由没命中时，退回 ThinkPHP 的多模块解析：
		// /index/user/read/id/1 → 注册键 /index/user/read + 参数 {id: "1"}
		if mh, mvs, ok := a.moduleHandler(reqPath, r.Method); ok {
			h, vars = mh, mvs
		} else {
			h = a.miss
			if h == nil {
				h = func(c *Context) (any, error) {
					return nil, Abort(http.StatusNotFound, "route not found: "+c.URL.Path)
				}
			}
		}
	}
	c.SetRouteVars(vars)
	a.serve(c, w, r, h)
}

// serve 执行已确定的 handler 并写出响应。
//
// 从 ServeHTTP 抽出来是因为有两条进入路径：域名组内匹配与默认组匹配。
// 两者的「执行 + 会话提交 + 错误渲染」逻辑必须完全一致，
// 复制一份迟早会漏改其中一处（比如忘了 commitSession）。
func (a *App) serve(c *Context, w http.ResponseWriter, r *http.Request, h Handler) {
	// 收尾钩子用 defer 而不是在末尾直接调用：serve 里有 5 处提前 return
	// （app_begin 失败、handler 报错、写入失败…），逐处补调用迟早漏一处，
	// 漏掉的表现是「错误页面正常显示，但中间件缓冲的内容悄悄丢了」。
	// defer 会带上当时的返回值，但要显式传——用闭包捕获命名返回值更直观，
	// 这里用一个变量接住。
	var flushErr error
	defer func() { runResponseFlusher(c, flushErr) }()
	// 注意：flushErr 在每条出错路径上都会被赋值（见下面的 flushErr = err）。

	// panic 兜底：声明在 flusher 之后（LIFO 后声明先执行），恢复发生在
	// 收尾之前，500 页才能经缓冲链正常写出。此前 panic 会穿透到 net/http——
	// 客户端拿到连接重置、会话不落盘、错误渲染器完全接不到。
	defer func() {
		rec := recover()
		if rec == nil {
			return
		}
		var perr error
		if e, ok := rec.(error); ok {
			perr = e // panic(Abort(...)) 场景：StatusOf 能映射出正确状态码
		} else {
			perr = fmt.Errorf("panic: %v", rec)
		}
		a.Log().Error("panic recovered", "err", perr, "method", r.Method, "path", r.URL.Path, "stack", string(debug.Stack()))
		a.commitSession(c)
		if tw := writeTrackerOf(c.Writer); tw == nil || tw.wrote {
			// 响应已开写（流式输出中途 panic）：无法再补 500 页，只能记日志。
			// 不渲染是为了避免 "superfluous WriteHeader" 污染日志。
			return
		}
		flushErr = perr
		a.errs.Render(c, perr)
	}()

	// app_begin：路由已匹配，请求参数可用。监听器出错时走统一错误处理，
	// 不再执行 handler——与 ThinkPHP 的 Hook::listen('app_begin') 行为一致。
	// 只有注册过监听器时才 Fire，避免每次请求都做一次 map 查找。
	if a.hasEvents() {
		if err := a.Events().Fire(event.AppBegin, event.WithData("context", c), event.WithData("path", r.URL.Path)); err != nil {
			flushErr = err
			a.commitSession(c)
			a.errs.Render(c, err)
			return
		}
	}

	out, err := a.invoke(c, h)

	// 必须在写响应体之前提交会话：Set-Cookie 只有在 WriteHeader 之前设置才生效
	a.commitSession(c)

	if err != nil {
		flushErr = err
		// 中间件自己写了响应并调用 c.Abort()：不再输出，否则
		// net/http 会报 "superfluous WriteHeader"
		if errors.Is(err, ErrResponseWritten) {
			return
		}
		a.errs.Render(c, err)
		return
	}

	// handler 返回 nil 表示「响应已自行处理」（例如直接 WriteTo），不输出空响应
	if out == nil {
		return
	}

	resp, err := Negotiate(out)
	if err != nil {
		flushErr = err
		a.errs.Render(c, err)
		return
	}
	// 写 c.Writer 而不是形参 w：中间件可能替换 c.Writer 来缓冲或改写响应
	// （trace 面板、CORS 都在这么做）。用 w 会绕过它们，
	// 表现就是「中间件装了但完全没效果」——这类问题很难从现象反推。
	werr := writeResponse(c, resp)
	if werr != nil {
		flushErr = werr
		a.Log().Error("write response failed", "err", werr)
	}
}

// writeResponse 在请求链路里写出协商结果。
//
// 流式 Content 可 Seek 时升级为 http.ServeContent：自动获得 Range
// （断点续传/拖动进度条）、If-Modified-Since（配 ModTime）与 206/416
// 状态语义。name 传空串——Content-Type 已由 applyHeader 显式设置，
// 不让 ServeContent 按扩展名猜测覆盖。
func writeResponse(c *Context, resp *Response) error {
	if resp.Content != nil {
		resp.applyHeader(c.Writer)
		if rs, ok := resp.Content.(io.ReadSeeker); ok {
			// ServeContent 自己写错误页（416/500），不返回错误——
			// 出错细节在它内部已按 HTTP 语义响应给客户端。
			defer closeContent(resp.Content)
			http.ServeContent(c.Writer, c.Request, "", resp.ModTime, rs)
			return nil
		}
		return resp.writeContent(c.Writer, resp.statusOrOK())
	}
	return resp.WriteTo(c.Writer)
}

// ResponseFlusher 是响应写出后的收尾钩子。
//
// 只定义接口、不依赖具体实现：框架不该认识 trace 这类可选功能。
// 任何中间件都可以通过 Context.OnResponseFlush 注册实现来接管收尾。
type ResponseFlusher interface {
	FlushResponse(err error)
}

// responseFlusherFunc 让函数也能作为收尾钩子（OnResponseFlushFunc 的载体）。
type responseFlusherFunc func(error)

func (f responseFlusherFunc) FlushResponse(err error) { f(err) }

// OnResponseFlush 注册响应写出后的收尾钩子（v0.4 起的正式 API，
// 取代 WithResponseFlusher 的 request context 透传临时机制）。
//
// 典型用途：Trace 面板、响应缓存回放——都要等响应体写出之后才能做
// 最后一步（追加面板 / 内容入缓存）。
//
//   - FIFO：先注册先收尾。中间件链里内层先返回、先注册，因此内层
//     先收尾——它把缓冲回放给外层 writer，外层（trace）最后收尾时
//     才能拿到完整内容再追加面板；
//   - err 是整个请求的最终错误（handler 错误或写出错误）；
//   - 钩子在 Context 归还池子之前执行（serve 的 defer 先于 reset），
//     钩子里可以继续读 c；
//   - 钩子在请求 goroutine 上同步执行，不要在里面再起重活。
func (c *Context) OnResponseFlush(f ResponseFlusher) {
	c.flushers = append(c.flushers, f)
}

// OnResponseFlushFunc 是 OnResponseFlush 的函数便捷形态：
//
//	c.OnResponseFlushFunc(func(err error) { log.Info("done", "err", err) })
func (c *Context) OnResponseFlushFunc(fn func(err error)) {
	c.OnResponseFlush(responseFlusherFunc(fn))
}

// WithResponseFlusher 把收尾器挂到请求上。
//
// Deprecated: v0.4 起改用 Context.OnResponseFlush —— 钩子直接挂
// Context（pooled，reset 自动清空），不再经 request context 链拷贝。
// 本函数保留为转发壳，将在 v1.0 移除。
func WithResponseFlusher(c *Context, f ResponseFlusher) {
	c.OnResponseFlush(f)
}

// runResponseFlusher 执行已注册的收尾器。
func runResponseFlusher(c *Context, err error) {
	for _, f := range c.flushers {
		f.FlushResponse(err)
	}
}

// commitSession 把会话写回存储并同步 Cookie。
func (a *App) commitSession(c *Context) {
	if c.session == nil || c.Request == nil {
		return
	}
	if err := c.session.Commit(c.Request.Context(), c.Writer, c.Request); err != nil {
		a.Log().Error("session commit failed", "err", err)
	}
}

// invoke 执行中间件链 + handler。
func (a *App) invoke(c *Context, h Handler) (out any, err error) {
	idx := -1
	var next Next
	next = func() error {
		idx++
		if idx < len(a.mw) {
			return a.mw[idx](c, next)
		}
		var e error
		out, e = h(c)
		return e
	}
	err = next()
	return out, err
}

// ── 错误渲染 ────────────────────────────────────────────────────────

type defaultErrors struct{ app *App }

func (d *defaultErrors) Render(c *Context, err error) {
	code, msg := StatusOf(err)
	if d.app.debug {
		msg = err.Error()
	}
	_ = JSON(map[string]any{"code": code, "msg": msg}, code).WriteTo(c.Writer)
}

// Boot 加载配置、初始化日志与容器（对应 ThinkPHP 的 App::initialize）。
func (a *App) Boot(opts ...Option) error {
	if a.booted.Load() {
		return nil
	}

	o := bootOptions{basePath: "."}
	for _, fn := range opts {
		fn(&o)
	}

	// 1. .env（真实环境变量优先）
	envFile := o.envFile
	if envFile == "" {
		envFile = o.basePath + "/.env"
	}
	if err := config.LoadEnvFile(envFile); err != nil {
		return fmt.Errorf("boot: load env: %w", err)
	}

	// 2. 配置文件
	cfg := config.New()
	cfgDir := o.configDir
	if cfgDir == "" {
		cfgDir = o.basePath + "/config"
	}
	if err := cfg.LoadDir(cfgDir); err != nil {
		return fmt.Errorf("boot: load config: %w", err)
	}
	cfg.ApplyEnv("RISE")
	config.SetDefault(cfg)
	a.cfg = cfg

	// 3. 调试开关（选项优先于配置）
	//
	// 必须靠 debugSet 区分「没调用 WithDebug」和「显式设成 false」：
	// cfg.Bool 的默认值参数只在键缺失时兜底，单靠它无法表达"选项优先"。
	if o.debugSet {
		a.debug = o.debug
	} else {
		a.debug = cfg.Bool("app.debug")
	}

	// 4. 日志
	logDir := o.logDir
	if logDir == "" {
		logDir = o.basePath + "/runtime/log"
	}
	lg := log.New(log.Options{
		Level: log.ParseLevel(cfg.String("log.level", "info")),
		Dir:   logDir,
		JSON:  cfg.Bool("log.json", false),
	})
	log.SetDefault(lg)
	a.log = lg

	// 4.5 可信代理：Context.IP() 只在直连地址可信时解析 XFF。
	// 未配置时只信 RemoteAddr——任何客户端都能伪造 XFF 头，
	// 盲信它会污染限流、审计与封禁。
	if raw, ok := cfg.Get("app.trusted_proxies"); ok {
		for _, item := range toStringSlice(raw) {
			cidr := item
			if !strings.Contains(cidr, "/") {
				cidr += "/32"
			}
			_, ipnet, err := net.ParseCIDR(cidr)
			if err != nil {
				return fmt.Errorf("rise: app.trusted_proxies 项 %q 不是合法的 IP/CIDR: %w", item, err)
			}
			a.trustedCIDRs = append(a.trustedCIDRs, ipnet)
		}
	}

	// 5. 容器
	a.box.Set("app", a)
	a.box.Set("config", cfg)
	a.box.Set("log", lg)

	// 6. 生产环境禁止调试
	//
	// 配置里的 debug=true 一律拒绝启动——配置事故把堆栈页带上线是真实存在的
	// 事故类型。WithDebug 是显式 opt-in：它的用途就是生产临时排查，因此放行，
	// 但打 Warn 留痕——「谁在生产开了调试」必须能从日志里查回来。
	if cfg.String("app.env", "local") == "production" && a.debug {
		if !o.debugSet {
			return fmt.Errorf("boot: app.debug must be false in production（临时排查请用 rise.WithDebug(true) 显式开启）")
		}
		lg.Warn("production 下通过 rise.WithDebug(true) 显式开启调试，排查完请立即移除——该选项会暴露内部错误细节")
	}

	// 7. 缓存与会话
	cs, err := buildCache(cfg, o.basePath)
	if err != nil {
		return fmt.Errorf("boot: init cache: %w", err)
	}
	a.cache = cs
	cache.SetDefault(cs)

	sm, err := buildSessions(cfg, o.basePath)
	if err != nil {
		return fmt.Errorf("boot: init session: %w", err)
	}
	a.sessions = sm

	// 7.5 签名 Cookie（对应 TP 的 Cookie 门面）。
	// 密钥从 app.key 读，.env 里写 APP_KEY=... 即可覆盖。
	// 注意 ApplyEnv 只覆盖 yaml 里已存在的键——这里显式读环境变量兜底，
	// 避免「运维设了 APP_KEY 但 yaml 没写 key 键」时静默不签名。
	secret := cfg.String("app.key")
	if secret == "" {
		secret = os.Getenv("APP_KEY")
	}
	jarOpt := cookie.Options{
		Path:   cfg.String("cookie.path", "/"),
		Domain: cfg.String("cookie.domain"),
		Secure: cfg.Bool("cookie.secure", false),
	}
	switch cfg.String("cookie.samesite", "lax") {
	case "strict":
		jarOpt.SameSite = http.SameSiteStrictMode
	case "none":
		jarOpt.SameSite = http.SameSiteNoneMode
	default:
		jarOpt.SameSite = http.SameSiteLaxMode
	}
	if secret == "" {
		lg.Warn("app.key 未配置，Cookie 不签名——不要在 Cookie 里存需要防篡改的值（生成方式：openssl rand -base64 32）")
		a.cookieJar = cookie.New(jarOpt)
	} else {
		sk, err := cookie.ParseSecret(secret)
		if err != nil {
			return fmt.Errorf("boot: app.key: %w", err)
		}
		jarOpt.Secret = sk
		a.cookieJar = cookie.New(jarOpt)
	}

	// 8. 模板引擎
	ve := thinktpl.New(resolveDir(o.basePath, cfg.String("view.dir", "view")),
		thinktpl.WithTagLib(o.taglibs...))
	ve.SetDev(a.debug) // 调试模式下改模板立即生效
	a.viewEng = ve

	// {url} 标签的路由生成绑定本 App 的路由表。thinktpl 不能反向
	// import rise，只能由框架注入；多 App 并存时后 Boot 的覆盖前一个。
	thinktpl.SetURLBuilder(func(name string, params map[string]any) string {
		return a.URL(name, params)
	})

	// 9. Trace 面板（框架约定：app.trace + debug 自动挂载）。
	// 中间件按注册顺序执行，这里先挂意味着 trace 在用户后续 Use 的
	// 中间件（如请求缓存）外侧——面板才能拿到完整响应再追加内容。
	if cfg.Bool("app.trace", false) {
		tf := traceFactory.Load()
		switch {
		case !a.debug:
			lg.Warn("app.trace 已开启，但仅 debug 模式生效（app.debug=false，面板未挂载）")
		case tf == nil:
			lg.Warn("app.trace 已开启，但 trace 能力未启用——在 main.go 加一行：\n" +
				"  import _ \"github.com/baibanser/risego-framework/trace\"")
		default:
			a.Use((*tf)(cfg))
			lg.Info("trace panel enabled")
		}
	}

	a.booted.Store(true)
	SetDefault(a)
	return nil
}

// Run 启动 HTTP 服务并处理优雅退出。
func (a *App) Run(addr ...string) error {
	if !a.booted.Load() {
		if err := a.Boot(); err != nil {
			return err
		}
	}

	listen := "0.0.0.0:8000"
	if len(addr) > 0 && addr[0] != "" {
		listen = addr[0]
	} else if v := a.Config().String("app.addr"); v != "" {
		listen = v
	}

	// Server 超时默认值：只设 ReadHeaderTimeout 会让慢速读 body、
	// 挂死连接、空闲连接长期占住 fd——这些正是 slowloris 变体的攻击面。
	// 四项全部可经 app.server_* 覆盖；取 0（显式配置为 0）表示关闭该项超时。
	readTimeout := a.Config().Duration("app.server_read_timeout", 30*time.Second)
	writeTimeout := a.Config().Duration("app.server_write_timeout", 60*time.Second)
	idleTimeout := a.Config().Duration("app.server_idle_timeout", 120*time.Second)
	maxHeaderBytes := a.Config().Int("app.server_max_header_bytes", http.DefaultMaxHeaderBytes)

	srv := &http.Server{
		Addr:              listen,
		Handler:           a,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}

	done := make(chan struct{})
	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
		select {
		case <-sig:
		case <-done:
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		a.Log().Info("shutting down", "addr", listen)
		_ = srv.Shutdown(ctx)
	}()

	// 先 Listen 再打日志：端口被占用时若先打 "server started"，
	// 日志显示已启动、实际起不来，只能靠退出码猜。
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		close(done)
		return fmt.Errorf("rise: 监听 %s 失败: %w", listen, err)
	}

	// ln.Addr() 拿到实际地址：配置写 :0 时这里能看到真实端口
	a.Log().Info("server started", "addr", ln.Addr().String(), "debug", a.debug)

	err = srv.Serve(ln)
	close(done)

	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Close 释放资源（数据库连接池、缓存、会话、日志文件句柄）。
//
// 某一项失败不中断后续关闭：Close 的职责是尽量释放，不是遇错即弃。
// 全部错误用 errors.Join 聚合返回，调用方不会漏掉任何一处的释放失败。
func (a *App) Close() error {
	var errs []error
	if a.dbConn != nil {
		a.dbConn.Close() // pgx.Conn.Close 无返回值：底层 pgxpool.Close 亦不返回错误
	}
	if a.cache != nil {
		errs = append(errs, a.cache.Close())
	}
	if a.sessions != nil {
		errs = append(errs, a.sessions.Close())
	}
	if a.log != nil {
		errs = append(errs, a.log.Close())
	}
	return errors.Join(errs...)
}

// ── 启动选项 ────────────────────────────────────────────────────────

type bootOptions struct {
	basePath  string
	configDir string
	envFile   string
	logDir    string
	debug     bool
	debugSet  bool // WithDebug 是否被显式调用——区分「没设置」与「显式设成 false」
	taglibs   []thinktpl.TagLib
}

// Option 是 Boot 的可选参数。
type Option func(*bootOptions)

// WithBasePath 设置项目根目录（默认当前目录）。
func WithBasePath(p string) Option {
	return func(o *bootOptions) { o.basePath = p }
}

// WithConfigDir 设置配置目录（默认 <base>/config）。
func WithConfigDir(p string) Option {
	return func(o *bootOptions) { o.configDir = p }
}

// WithEnvFile 设置 .env 路径（默认 <base>/.env）。
func WithEnvFile(p string) Option {
	return func(o *bootOptions) { o.envFile = p }
}

// WithLogDir 设置日志目录（默认 <base>/runtime/log）。
func WithLogDir(p string) Option {
	return func(o *bootOptions) { o.logDir = p }
}

// WithDebug 强制开启/关闭调试模式（覆盖配置）。
//
// 生产环境（app.env=production）默认拒绝 debug=true，只有本选项能显式放行，
// 并在启动日志打 Warn 留痕——用于临时排查，排查完请移除。
func WithDebug(v bool) Option {
	return func(o *bootOptions) {
		o.debug = v
		o.debugSet = true
	}
}

// WithTemplateTagLibs 注册自定义模板标签库（thinktpl.TagLib 的实现），
// Boot 后全部模板可用库内标签。标签与内置标签重名会在模板编译时报错。
func WithTemplateTagLibs(libs ...thinktpl.TagLib) Option {
	return func(o *bootOptions) { o.taglibs = append(o.taglibs, libs...) }
}

// ── 默认实例（对应 ThinkPHP 的 app() 容器实例）────────────────────────

var current atomic.Pointer[App]

// SetDefault 设置包级函数使用的默认应用。
func SetDefault(a *App) { current.Store(a) }

// Default 返回默认应用，未设置时创建一个未 Boot 的空应用。
func Default() *App {
	if a := current.Load(); a != nil {
		return a
	}
	a := New()
	current.CompareAndSwap(nil, a)
	return current.Load()
}

// ── 路由元数据与 URL 生成 ─────────────────────────────────────────────

// RouteInfo 描述一条已注册的路由（供 route:list 与调试页使用）。
type RouteInfo struct {
	Method string
	Path   string
	Name   string
}

// Route 是注册时返回的句柄，用于给路由命名。
//
//	app.Get("/user/:id", user.Read).Name("user.read")
type Route struct {
	app *App
	idx int
}

// Name 给路由命名，之后可用 URL(name, params) 反查地址。
//
// 路由名全局唯一：重名在注册期 fail-fast panic（审查 Y8——此前
// names[name] 静默覆盖，URL 反查悄悄指向后注册者）。同一 Route 重复
// 调 Name 传同一个名字是幂等操作，不视为冲突。
//
// 域名路由（Host.Get 等）返回的 Route 不绑定全局索引，不支持命名
// 与元数据查询，调用会得到明确 panic（审查 T2-C3——此前是 index
// out of range [-1] 的裸崩溃）。
func (r *Route) Name(name string) *Route {
	if r.idx < 0 {
		panic("rise: 域名路由不暴露全局命名——Host 组内的路由不支持 Name/URL 反查")
	}
	if old, ok := r.app.names[name]; ok && old != r.idx {
		panic(fmt.Sprintf("rise: 路由名 %q 已被 %s %s 占用",
			name, r.app.routes[old].Method, r.app.routes[old].Path))
	}
	r.app.routes[r.idx].Name = name
	r.app.names[name] = r.idx
	return r
}

// Path 返回路由路径。
func (r *Route) Path() string {
	if r.idx < 0 {
		panic("rise: 域名路由不暴露 Route.Path()")
	}
	return r.app.routes[r.idx].Path
}

// Method 返回路由方法。
func (r *Route) Method() string {
	if r.idx < 0 {
		panic("rise: 域名路由不暴露 Route.Method()")
	}
	return r.app.routes[r.idx].Method
}

// Alias 给路径起别名（路由别名）：alias 上的一切请求按 target 匹配。
//
//	app.Alias("/articles", "/posts")
//	app.Alias("/p/:id", "/posts/:id") // 参数段原样跟随
//
// 别名在路由查找之前解析（在伪静态剥离之后），对默认路由与域名
// 路由都生效；别名可以指向另一个别名，但禁止成环——注册时检测，
// 成环直接 panic（循环重定向是配置事故，等到线上 404 才发现太晚）。
// target 是否真的注册了路由不在 Alias 的职责内：没注册就照常 404，
// 不做「别名必须指向存在路由」的校验，允许先起别名后注册路由。
//
// 仅注册期调用：别名表在请求期被并发读取。
func (a *App) Alias(alias, target string) {
	alias = normalizeAliasPath(alias)
	target = normalizeAliasPath(target)
	if alias == target {
		panic(fmt.Sprintf("rise: 别名 %s 不能指向自己", alias))
	}

	// 沿 target 链走下去，若回到 alias 自身就是环
	cur := target
	for i := 0; i <= len(a.alias); i++ {
		if cur == alias {
			panic(fmt.Sprintf("rise: 别名成环: %s → %s → %s", alias, target, alias))
		}
		next, ok := a.alias[cur]
		if !ok {
			break
		}
		cur = next
	}
	a.alias[alias] = target

	// 注册期预编译：含参数段的别名进桶（按段数索引），
	// 请求期零切分。纯静态别名由 a.alias 精确匹配覆盖，不进桶。
	if strings.Contains(alias, ":") {
		ca := compileAlias(alias, target)
		// A3：alias 与 target 的参数数必须一致——不一致时要么多余捕获
		// 被静默丢弃、要么字面 ":z" 记号残留在路径里进路由参数值，
		// 全是运行期才暴露的配置事故，注册期 fail-fast。
		if len(ca.aParams) != len(ca.tParams) {
			panic(fmt.Sprintf("rise: 别名 %s 与目标 %s 参数段数量不一致（%d vs %d）",
				alias, target, len(ca.aParams), len(ca.tParams)))
		}
		n := len(ca.aSegs)
		// A1：重注册先移除桶内旧条目——a.alias 直接覆盖，桶却 append，
		// 旧条目注册序在前会继续生效，「改指」变成新旧两份并存。
		bucket := a.aliasBySegs[n]
		kept := make([]compiledAlias, 0, len(bucket)+1)
		for _, old := range bucket {
			if segsEqual(old.aSegs, ca.aSegs) {
				continue
			}
			kept = append(kept, old)
		}
		a.aliasBySegs[n] = append(kept, ca)
	}
}

// segsEqual 判断两段切片是否完全相等（别名重注册的旧条目比对）。
func segsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// compiledAlias 是一条参数化别名的预编译产物。
type compiledAlias struct {
	tSegs   []string // target 的段
	tParams []int    // target 中参数段的下标（按出现顺序）
	aSegs   []string // alias 的段
	aParams []int    // alias 中参数段的下标
}

func compileAlias(alias, target string) compiledAlias {
	ca := compiledAlias{aSegs: splitAliasSegs(alias), tSegs: splitAliasSegs(target)}
	for i, s := range ca.aSegs {
		if strings.HasPrefix(s, ":") {
			ca.aParams = append(ca.aParams, i)
		}
	}
	for i, s := range ca.tSegs {
		if strings.HasPrefix(s, ":") {
			ca.tParams = append(ca.tParams, i)
		}
	}
	return ca
}

// normalizeAliasPath 规范化别名路径：以 / 开头、不以 / 结尾。
func normalizeAliasPath(p string) string {
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if p == "/" {
		// A4：根路径别名不能剥成空串——空键在精确匹配里永不命中，
		// Alias("/", "/posts") 会变成死配置
		return p
	}
	return strings.TrimSuffix(p, "/")
}

// resolveAlias 把别名路径解析为最终目标。
//
// 别名支持参数段：alias "/articles/:id" 能匹配请求 "/articles/42"，
// 捕获的参数值代入 target 的对应段（"/posts/:id" → "/posts/42"）。
// 链式跟随，有环保护（注册时已拒绝成环，这里是兜底）。
func (a *App) resolveAlias(path string) string {
	for i := 0; i < len(a.alias)+1; i++ {
		next, ok := a.matchAlias(path)
		if !ok {
			return path
		}
		path = next
	}
	return path
}

// matchAlias 找第一条匹配 path 的别名，返回代入参数后的目标路径。
//
// 匹配规则：段数相同；静态段全等；alias 的参数段（:name）匹配任意
// 非空段并捕获。target 的参数段按捕获值一一替换（注册期校验参数数
// 一致，审查 A3，不存在多余捕获或字面记号残留）。
//
// 实现走注册期预编译的桶（aliasBySegs）：请求期只按段数取桶、
// 逐段比对，不再对每条别名做字符串切分（P2 红线）。
// 同桶内按注册顺序匹配——比旧实现的 map 随机遍历多了一层确定性。
func (a *App) matchAlias(path string) (string, bool) {
	// 中段空段路径（"//a/5"）不参与别名匹配：splitAliasSegs 的 Trim 会把
	// 空段折叠掉，让别名比路由内核更宽容——同一条路径两层语义不一致。
	// 与 radix 内核保持同一条规则：中段有空段一律按未命中处理。
	if strings.Contains(path, "//") {
		return path, false
	}

	// 精确匹配快速路径（也是无参数别名的常规路径）
	if target, ok := a.alias[path]; ok {
		return target, true
	}

	// A2：静态别名的精确键不含尾斜杠（normalizeAliasPath 剥掉了它），
	// 请求 "/articles/" 若不补一次去尾斜杠查找，会绕过别名直接 404——
	// 而同路径在路由内核是容忍尾斜杠的。参数化别名经 splitAliasSegs
	// 天然容忍尾斜杠，这里补齐静态别名的一致性。
	if len(path) > 1 && strings.HasSuffix(path, "/") {
		if target, ok := a.alias[strings.TrimSuffix(path, "/")]; ok {
			return target, true
		}
	}

	segs := splitAliasSegs(path)
	for _, ca := range a.aliasBySegs[len(segs)] {
		var params []string
		matched := true
		for _, pi := range ca.aParams {
			params = append(params, segs[pi])
		}
		for i, s := range ca.aSegs {
			if strings.HasPrefix(s, ":") {
				continue
			}
			if s != segs[i] {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}

		out := make([]string, len(ca.tSegs))
		copy(out, ca.tSegs)
		pi := 0
		for _, ti := range ca.tParams {
			if pi < len(params) {
				out[ti] = params[pi]
				pi++
			}
		}
		return "/" + strings.Join(out, "/"), true
	}
	return path, false
}

// splitAliasSegs 把路径拆成段；根路径返回空切片。
func splitAliasSegs(p string) []string {
	p = strings.Trim(p, "/")
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}

// Routes 返回全部已注册路由的快照。
func (a *App) Routes() []RouteInfo {
	out := make([]RouteInfo, len(a.routes))
	copy(out, a.routes)
	return out
}

// buildFromRoute 由命名路由定义生成地址，未用到的参数自动拼成查询串。
//
//	app.Get("/user/:id", h).Name("user.read")
//	app.URL("user.read", map[string]any{"id": 7, "tab": "info"})
//	// → /user/7?tab=info
//
// 必填参数缺失时返回空串（调用方自行降级）。参数值含 "/" 时同样返回
// 空串（U1：单段参数按两段匹配必然 404，与其生成必死地址不如显式降级）。
func (a *App) buildFromRoute(idx int, params ...map[string]any) string {
	def := a.routes[idx]
	rest := map[string]any{}
	if len(params) > 0 {
		for k, v := range params[0] {
			rest[k] = v
		}
	}

	segments := strings.Split(strings.TrimPrefix(def.Path, "/"), "/")
	var b strings.Builder
	for i, seg := range segments {
		if i > 0 {
			b.WriteByte('/')
		}
		if strings.HasPrefix(seg, ":") {
			key := seg[1:]
			v, ok := rest[key]
			if !ok {
				return ""
			}
			s := fmt.Sprint(v)
			// U1：参数值含 "/" 时生成与匹配无法往返——请求侧拿到的是
			// 解码后的路径（%2F 已还原成 "/"），单段参数按两段匹配必然
			// 404。与其生成一条必死地址，不如按「缺失参数」同款约定
			// 返回空串，让调用方显式降级。
			if strings.Contains(s, "/") {
				return ""
			}
			b.WriteString(url.PathEscape(s))
			delete(rest, key)
			continue
		}
		b.WriteString(seg)
	}

	out := "/" + b.String()
	if out == "/" && len(segments) == 1 && segments[0] == "" {
		out = "/"
	}

	if len(rest) > 0 {
		keys := make([]string, 0, len(rest))
		for k := range rest {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		q := url.Values{}
		for _, k := range keys {
			q.Set(k, fmt.Sprint(rest[k]))
		}
		out += "?" + q.Encode()
	}
	return out
}

// methodNotAllowed 生成 405 或 OPTIONS 响应。
//
// F10 迁移修复：405 做内容协商——浏览器（Accept: text/html）拿错误页，
// 对齐 TP 的错误页行为；API/AJAX 客户端仍拿 JSON（默认 Accept 不含
// text/html，行为不变）。
//
// OPTIONS 已按 RFC 处理（204+Allow）。route:gen 生成的 Any 路由会让
// OPTIONS 落到业务 action——不做自动拦截：会破坏 CORS 预检等对
// OPTIONS 有真实语义的 handler（同族待议项的裁决：维持现状）。
func (a *App) methodNotAllowed(r *http.Request, allowed []string) *Response {
	allow := strings.Join(allowed, ", ")

	if r.Method == http.MethodOptions {
		return NoContent().SetHeader("Allow", allow)
	}

	if wantsHTML(r) {
		resp := HTML(methodNotAllowedPage(r, allow), http.StatusMethodNotAllowed)
		resp.SetHeader("Allow", allow)
		return resp
	}

	resp := JSON(map[string]any{
		"code": http.StatusMethodNotAllowed,
		"msg":  "method not allowed: " + r.Method,
	}, http.StatusMethodNotAllowed)
	resp.SetHeader("Allow", allow)
	return resp
}

// wantsHTML 判断请求是否来自浏览器。协商口径与 exception.Renderer 一致：
// AJAX 与显式声明要 JSON 的请求永远拿 JSON，避免前端拿到一页 HTML。
func wantsHTML(r *http.Request) bool {
	accept := r.Header.Get("Accept")
	if strings.Contains(accept, "application/json") {
		return false
	}
	if r.Header.Get("X-Requested-With") == "XMLHttpRequest" {
		return false
	}
	return strings.Contains(accept, "text/html")
}

// methodNotAllowedPage 渲染 405 错误页。风格与 exception 调试页一致，
// 但 405 是客户端错误——不放堆栈，只讲清「路径存在、方法不对、允许什么」。
func methodNotAllowedPage(r *http.Request, allow string) string {
	var b strings.Builder
	title := "405 · Method Not Allowed"
	b.WriteString(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">`)
	b.WriteString(`<meta name="viewport" content="width=device-width,initial-scale=1">`)
	fmt.Fprintf(&b, `<title>%s · RiseGo</title>`, html.EscapeString(title))
	b.WriteString(`<style>
:root{color-scheme:light dark}
body{margin:0;padding:80px 24px;font:14px/1.65 -apple-system,BlinkMacSystemFont,"Segoe UI",system-ui,sans-serif;
     background:#fbfbfa;color:#1a1a1a}
.wrap{max-width:560px;margin:0 auto}
h1{margin:0 0 6px;font-size:20px;font-weight:600}
.badge{display:inline-block;padding:2px 8px;border-radius:6px;background:#fdecec;color:#b42318;
       font-size:12px;font-weight:500;margin-bottom:14px}
.msg{margin:0 0 12px;font-size:15px;color:#444;word-break:break-all}
code{padding:1px 6px;background:#f0f0ed;border-radius:4px;font:13px ui-monospace,SFMono-Regular,Menlo,monospace}
.foot{margin-top:36px;color:#999;font-size:12px}
@media (prefers-color-scheme:dark){
 body{background:#131313;color:#ededed}
 .badge{background:#3a1715;color:#ff9b91}
 .msg{color:#b4b4b4}
 code{background:#1b1b1b}
}
</style></head><body><div class="wrap">`)
	fmt.Fprintf(&b, `<span class="badge">%s</span>`, html.EscapeString(title))
	b.WriteString(`<h1>请求方法不被允许</h1>`)
	fmt.Fprintf(&b, `<p class="msg">路径 <code>%s</code> 存在，但不接受 <code>%s</code> 请求。</p>`,
		html.EscapeString(r.URL.Path), html.EscapeString(r.Method))
	fmt.Fprintf(&b, `<p class="msg">允许的方法：<code>%s</code></p>`, html.EscapeString(allow))
	b.WriteString(`<div class="foot">RiseGo</div></div></body></html>`)
	return b.String()
}

// URL 用默认应用生成地址（命名路由优先，斜杠形式走模块寻址，见 App.URL）。
func URL(name string, params ...map[string]any) string {
	return Default().URL(name, params...)
}

// URL 生成地址。反查顺序与 TP 的 Url::build 一致：
//
//  1. 命名路由（点分名）：URL("user.read", {"id": 7}) → /user/7。
//     路由名不存在或必填参数缺失时返回空串（调用方自行降级）。
//  2. 模块寻址（TP 迁移兼容，斜杠形式）：URL("user/read") → /user/read。
//     规则见 moduleAddressURL。
func (a *App) URL(name string, params ...map[string]any) string {
	if idx, ok := a.names[name]; ok {
		return a.buildFromRoute(idx, params...)
	}
	if out, ok := a.moduleAddressURL(name, params...); ok {
		return out
	}
	return ""
}

// moduleAddressURL 实现 TP 迁移兼容的模块寻址 URL 生成。
//
// TP 的 url() 在路由名未命中时，直接按 模块/控制器/操作 拼地址
// （Url::parseUrl），不校验目标是否存在——生成侧宽松，无效地址在
// 请求期 404。这里保持同一语义：
//
//	URL("user/read")           → /user/read           （route:gen 注册形态，直连命中）
//	URL("index/user/read")     → /index/user/read     （手写形态，moduleHandler 剥前缀命中）
//	URL("user")                → /user                （控制器根，Index 的注册形态）
//	URL("user/read", {"id":7}) → /index/user/read/id/7（TP 默认 pathinfo 参数风格）
//
// 带参数时补默认模块前缀是刻意的：pathinfo 参数依赖 moduleHandler 注入，
// 而 moduleHandler 把首段当模块剥掉——不带前缀的 /user/read/id/7 会把
// read 当控制器、id 当操作，无法命中 /user/read。与 TP 行为一致
// （TP 生成的模块地址本来就带模块前缀）。
//
// 与 TP 的其他差异（有意）：
//   - 不追加伪静态后缀（请求侧对有无后缀等价，省一次配置读取）
//   - 参数值含 "/" 时改走查询串（pathinfo 单段无法往返，与 U1 同理）
//   - 不做 URL 绑定 / 别名路由（本框架无此机制）
func (a *App) moduleAddressURL(addr string, params ...map[string]any) (string, bool) {
	segs := strings.Split(strings.Trim(addr, "/"), "/")
	if len(segs) == 0 || len(segs) > 3 {
		return "", false
	}
	for _, s := range segs {
		// 点号属于路由名命名空间（route:gen 全部用点分名），
		// 混进来会把 user.read 当控制器生成 /user.read——拒绝。
		if s == "" || strings.ContainsAny(s, ".:?#") {
			return "", false
		}
	}

	var module, controller, action string
	switch len(segs) {
	case 1:
		controller = segs[0] // 控制器根：Index 的注册形态
	case 2:
		controller, action = segs[0], segs[1]
	case 3:
		module, controller, action = segs[0], segs[1], segs[2]
	}

	base := moduleRoutePath(module, controller, action)

	// 带参数时补默认模块前缀（见函数注释），并给单段形式补默认操作——
	// /index/user/id/7 会把 id 当操作，必须写成 /index/user/index/id/7。
	hasParams := len(params) > 0 && len(params[0]) > 0
	if hasParams && len(segs) < 3 {
		pol := a.currentURLPolicy()
		if len(segs) == 1 {
			action = pol.defaultAction
		}
		base = moduleRoutePath(pol.defaultModule, controller, action)
	}

	out := base
	query := url.Values{}
	if hasParams {
		keys := make([]string, 0, len(params[0]))
		for k := range params[0] {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := fmt.Sprint(params[0][k])
			if v == "" || strings.Contains(v, "/") {
				query.Set(k, v) // pathinfo 单段放不下的走查询串
				continue
			}
			out += "/" + url.PathEscape(k) + "/" + url.PathEscape(v)
		}
	}
	if len(query) > 0 {
		out += "?" + query.Encode()
	}
	return out, true
}
