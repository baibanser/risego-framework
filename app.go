package rise

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/baibanser/risego-framework/config"
	"github.com/baibanser/risego-framework/container"
	"github.com/baibanser/risego-framework/internal/radix"
	"github.com/baibanser/risego-framework/log"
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

	cfg   *config.Config
	box   *container.Container
	log   *log.Logger
	errs  ErrorRenderer
	debug bool

	booted atomic.Bool
	pool   sync.Pool
}

// New 创建一个应用实例。
func New() *App {
	a := &App{
		tree: radix.New(),
		box:  container.New(),
	}
	a.pool.New = func() any { return &Context{} }
	a.errs = &defaultErrors{app: a}
	return a
}

// Use 注册全局中间件，按注册顺序执行。
func (a *App) Use(mw ...Middleware) { a.mw = append(a.mw, mw...) }

// Get 注册 GET 路由。
func (a *App) Get(path string, h Handler) { a.tree.Add(http.MethodGet, path, h) }

// Post 注册 POST 路由。
func (a *App) Post(path string, h Handler) { a.tree.Add(http.MethodPost, path, h) }

// Put 注册 PUT 路由。
func (a *App) Put(path string, h Handler) { a.tree.Add(http.MethodPut, path, h) }

// Delete 注册 DELETE 路由。
func (a *App) Delete(path string, h Handler) { a.tree.Add(http.MethodDelete, path, h) }

// Any 注册不区分方法的路由。
func (a *App) Any(path string, h Handler) { a.tree.Add("*", path, h) }

// Miss 注册未命中时的兜底处理器。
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

// SetDebug 设置调试模式（测试与脚本装配用）。
func (a *App) SetDebug(v bool) *App {
	a.debug = v
	return a
}

// SetConfig 直接注入配置（跳过 Boot 的文件加载）。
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

// IsDebug 报告是否处于调试模式。
func (a *App) IsDebug() bool { return a.debug }

// SetErrorRenderer 覆盖错误渲染器。
func (a *App) SetErrorRenderer(r ErrorRenderer) {
	if r != nil {
		a.errs = r
	}
}

// ServeHTTP 实现 http.Handler。
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c := a.pool.Get().(*Context)
	c.reset(w, r)
	c.app = a
	defer func() {
		c.reset(nil, nil)
		a.pool.Put(c)
	}()

	hv, vars, matched := a.tree.Match(r.Method, r.URL.Path)
	h, _ := hv.(Handler)
	if !matched || h == nil {
		h = a.miss
		if h == nil {
			h = func(c *Context) (any, error) {
				return nil, Abort(http.StatusNotFound, "route not found: "+c.URL.Path)
			}
		}
	}
	c.SetRouteVars(vars)

	out, err := a.invoke(c, h)
	if err != nil {
		a.errs.Render(c, err)
		return
	}

	resp, err := Negotiate(out)
	if err != nil {
		a.errs.Render(c, err)
		return
	}
	if err := resp.WriteTo(w); err != nil {
		a.Log().Error("write response failed", "err", err)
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
	a.debug = cfg.Bool("app.debug", o.debug)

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

	// 5. 容器
	a.box.Set("app", a)
	a.box.Set("config", cfg)
	a.box.Set("log", lg)

	// 6. 生产环境禁止调试
	if cfg.String("app.env", "local") == "production" && a.debug {
		return fmt.Errorf("boot: app.debug must be false in production")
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
	if len(addr) > 0 {
		listen = addr[0]
	} else if v := a.Config().String("app.addr"); v != "" {
		listen = v
	}

	srv := &http.Server{
		Addr:              listen,
		Handler:           a,
		ReadHeaderTimeout: 10 * time.Second,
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

	a.Log().Info("server started", "addr", listen, "debug", a.debug)
	err := srv.ListenAndServe()
	close(done)

	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Close 释放资源（日志文件句柄等）。
func (a *App) Close() error {
	if a.log != nil {
		return a.log.Close()
	}
	return nil
}

// ── 启动选项 ────────────────────────────────────────────────────────

type bootOptions struct {
	basePath  string
	configDir string
	envFile   string
	logDir    string
	debug     bool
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
func WithDebug(v bool) Option {
	return func(o *bootOptions) { o.debug = v }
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
