package rise

import (
	"net/http"
	"strings"
)

// 资源路由（对应 ThinkPHP 的 Route::resource / REST 资源）。
//
//	app.Resource("/blog", rise.Resource{
//	    Index:   blog.Index,    // GET    /blog
//	    Create:  blog.Create,   // GET    /blog/create
//	    Save:    blog.Save,     // POST   /blog
//	    Read:    blog.Read,     // GET    /blog/:id
//	    Edit:    blog.Edit,     // GET    /blog/:id/edit
//	    Update:  blog.Update,   // PUT    /blog/:id
//	    Destroy: blog.Destroy,  // DELETE /blog/:id
//	})
//
// 一次注册七条，是后台管理最常用的形态。Go 里没法从「资源名」推导出
// 控制器方法，所以必须显式列出——但这也带来好处：哪条路由接了哪个
// handler，一眼能看出来，不必翻到 Resource 类里对照约定。
//
// 为 nil 的动作不注册（例如只读资源不传 Save/Update/Destroy）。
// 这样「部分开放」是显式的，而不是运行时 404。

// Resource 是一组 REST 动作的处理器。
type Resource struct {
	// Index 列表页：GET /path
	Index Handler
	// Create 新建表单：GET /path/create
	Create Handler
	// Save 保存新建：POST /path
	Save Handler
	// Read 详情：GET /path/:id
	Read Handler
	// Edit 编辑表单：GET /path/:id/edit
	Edit Handler
	// Update 更新：PUT /path/:id
	Update Handler
	// Destroy 删除：DELETE /path/:id
	Destroy Handler
}

// actions 返回实际需要注册的动作（跳过 nil）。
//
// 顺序固定为「列表 → 新建 → 详情 → 编辑」，注册顺序会影响 route:list
// 的显示顺序，固定的顺序让列表每次都一样，便于 diff。
func (r Resource) actions() []resourceAction {
	return []resourceAction{
		{http.MethodGet, "", "index", r.Index},
		{http.MethodGet, "/create", "create", r.Create},
		{http.MethodPost, "", "save", r.Save},
		{http.MethodGet, "/:id", "read", r.Read},
		{http.MethodGet, "/:id/edit", "edit", r.Edit},
		{http.MethodPut, "/:id", "update", r.Update},
		{http.MethodDelete, "/:id", "destroy", r.Destroy},
	}
}

// resourceAction 是一条待注册的资源路由。
type resourceAction struct {
	method string
	sub    string // 相对路径片段，空表示资源根
	name   string // 动作名，用于命名路由
	h      Handler
}

// Resource 注册一组 REST 资源路由。
//
// 命名规则：`资源名.动作`，资源名取 path 的最后一段。
//
//	app.Resource("/blog")  →  blog.index / blog.read / blog.update ...
//	app.Resource("/admin/post")  →  post.index / post.read ...
//
// 这样 `app.URL("blog.read", 1)` 能直接生成 `/blog/1`，
// 不必记住路径是怎么拼的。
func (a *App) Resource(path string, r Resource) []*Route {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	path = strings.TrimSuffix(path, "/")

	base := resourceName(path)

	var out []*Route
	for _, act := range r.actions() {
		if act.h == nil {
			continue
		}
		route := a.add(act.method, path+act.sub, act.h)
		route.Name(base + "." + act.name)
		out = append(out, route)
	}
	return out
}

// ResourceOnly 只注册指定的动作（对应 TP 的 only 参数）。
//
//	app.ResourceOnly("/blog", rise.Resource{...}, "index", "read")
//
// 动作名用小写：index / create / save / read / edit / update / destroy。
// 传了不存在的动作名会 panic——这是启动期的配置错误，
// 静默忽略会让「以为注册了其实没有」很难查。
func (a *App) ResourceOnly(path string, r Resource, only ...string) []*Route {
	return a.resourceFiltered(path, r, only, false)
}

// ResourceExcept 注册除指定动作外的全部（对应 TP 的 except 参数）。
func (a *App) ResourceExcept(path string, r Resource, except ...string) []*Route {
	return a.resourceFiltered(path, r, except, true)
}

// resourceFiltered 是 Only/Except 的共同实现。
func (a *App) resourceFiltered(path string, r Resource, names []string, except bool) []*Route {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	path = strings.TrimSuffix(path, "/")

	known := map[string]bool{}
	for _, act := range r.actions() {
		known[act.name] = true
	}
	for _, n := range names {
		if !known[strings.ToLower(n)] {
			panic("rise: unknown resource action " + n +
				" (want index/create/save/read/edit/update/destroy)")
		}
	}

	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[strings.ToLower(n)] = true
	}

	base := resourceName(path)

	var out []*Route
	for _, act := range r.actions() {
		if act.h == nil {
			continue
		}
		if except == want[act.name] {
			// except: 在名单里就跳过；only: 不在名单里就跳过
			continue
		}
		route := a.add(act.method, path+act.sub, act.h)
		route.Name(base + "." + act.name)
		out = append(out, route)
	}
	return out
}

// resourceName 从路径取资源名（最后一段）。
//
//	/blog        → blog
//	/admin/post  → post
//	/api/v1/tag  → tag
func resourceName(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i := len(parts) - 1; i >= 0; i-- {
		if p := parts[i]; p != "" {
			return p
		}
	}
	return "resource"
}
