package rise

import (
	"net/http"
	"strings"
)

// Group 是路由分组（对应 ThinkPHP 的 Route::group）。
// 分组的中间件在注册期就被包进 handler，运行期没有额外分层。
type Group struct {
	app    *App
	prefix string
	mw     []Middleware
}

// Group 创建一个路由分组。
//
//	app.Group("/admin", func(g *rise.Group) {
//	    g.Use(Auth{})
//	    g.Get("/user/:id", showUser)
//	})
func (a *App) Group(prefix string, fn func(*Group)) *Group {
	g := &Group{app: a, prefix: strings.TrimRight(prefix, "/")}
	if fn != nil {
		fn(g)
	}
	return g
}

// Use 给分组追加中间件，对后续注册的路由生效。
func (g *Group) Use(mw ...Middleware) *Group {
	g.mw = append(g.mw, mw...)
	return g
}

// Middleware 是 Use 的别名，便于链式书写。
func (g *Group) Middleware(mw ...Middleware) *Group { return g.Use(mw...) }

// Get 在分组内注册 GET 路由。
func (g *Group) Get(path string, h Handler) *Route { return g.add(http.MethodGet, path, h) }

// Post 在分组内注册 POST 路由。
func (g *Group) Post(path string, h Handler) *Route { return g.add(http.MethodPost, path, h) }

// Put 在分组内注册 PUT 路由。
func (g *Group) Put(path string, h Handler) *Route { return g.add(http.MethodPut, path, h) }

// Delete 在分组内注册 DELETE 路由。
func (g *Group) Delete(path string, h Handler) *Route { return g.add(http.MethodDelete, path, h) }

// Any 在分组内注册不区分方法的路由。
func (g *Group) Any(path string, h Handler) *Route { return g.add("*", path, h) }

// Group 在分组内再嵌套一层分组，中间件会叠加。
func (g *Group) Group(prefix string, fn func(*Group)) *Group {
	child := &Group{app: g.app, prefix: g.prefix + strings.TrimRight(prefix, "/"), mw: g.mw}
	if fn != nil {
		fn(child)
	}
	return child
}

func (g *Group) add(method, path string, h Handler) *Route {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return g.app.add(method, g.prefix+path, wrapHandler(h, g.mw))
}

// wrapHandler 把中间件链包进 handler。
func wrapHandler(h Handler, mws []Middleware) Handler {
	if len(mws) == 0 {
		return h
	}
	for i := len(mws) - 1; i >= 0; i-- {
		mw := mws[i]
		inner := h
		h = func(c *Context) (any, error) {
			var (
				out any
				e   error
			)
			next := func() error {
				out, e = inner(c)
				return e
			}
			if err := mw(c, next); err != nil {
				return nil, err
			}
			return out, e
		}
	}
	return h
}
