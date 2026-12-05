package rise

import (
	"net/http"
	"sync"

	"github.com/baibanser/risego-framework/internal/radix"
)

// App 是进程级单例：持有路由表、中间件栈与（M1 起的）配置、容器、数据库。
// 它本身就是一个 http.Handler，可以被任何标准库生态包裹。
type App struct {
	tree *radix.Tree
	mw   []Middleware
	miss Handler

	// HandleError 是统一异常处理入口，可被应用覆盖（对应 exception_handle）。
	HandleError func(c *Context, err error)
	// Debug 为真时错误响应包含明细。
	Debug bool

	pool sync.Pool
}

// New 创建一个应用实例。
func New() *App {
	a := &App{tree: radix.New()}
	a.pool.New = func() any { return &Context{} }
	return a
}

// Use 注册全局中间件，按注册顺序执行。
func (a *App) Use(mw ...Middleware) {
	a.mw = append(a.mw, mw...)
}

// Get 注册 GET 路由。
func (a *App) Get(path string, h Handler) { a.tree.Add(http.MethodGet, path, h) }

// Post 注册 POST 路由。
func (a *App) Post(path string, h Handler) { a.tree.Add(http.MethodPost, path, h) }

// Put 注册 PUT 路由。
func (a *App) Put(path string, h Handler) { a.tree.Add(http.MethodPut, path, h) }

// Delete 注册 DELETE 路由。
func (a *App) Delete(path string, h Handler) { a.tree.Add(http.MethodDelete, path, h) }

// Any 注册不区分方法的路由（ThinkPHP 的「操作」默认不区分请求方法）。
func (a *App) Any(path string, h Handler) { a.tree.Add("*", path, h) }

// Miss 注册未命中时的兜底处理器。
func (a *App) Miss(h Handler) { a.miss = h }

// Handler 返回标准库 http.Handler。
func (a *App) Handler() http.Handler { return a }

// ServeHTTP 实现 http.Handler。
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c := a.pool.Get().(*Context)
	c.reset(w, r)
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
		a.writeError(c, err)
		return
	}

	resp, err := Negotiate(out)
	if err != nil {
		a.writeError(c, err)
		return
	}
	_ = resp.WriteTo(w)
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

func (a *App) writeError(c *Context, err error) {
	if a.HandleError != nil {
		a.HandleError(c, err)
		return
	}
	code := http.StatusInternalServerError
	msg := "internal server error"
	if he, ok := err.(*HttpError); ok {
		code = he.Code
		msg = he.Msg
		if msg == "" {
			msg = http.StatusText(code)
		}
	}
	if a.Debug && code >= 500 {
		msg = err.Error()
	}
	resp := JSON(map[string]any{"code": code, "msg": msg}, code)
	_ = resp.WriteTo(c.Writer)
}
