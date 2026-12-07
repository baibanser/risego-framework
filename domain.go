package rise

import (
	"net"
	"net/http"
	"sort"
	"strings"

	"github.com/baibanser/risego-framework/internal/radix"
)

// 域名路由（对应 ThinkPHP 的 Route::domain）。
//
// 用途：同一个进程服务多个域名，按 Host 分发到不同的路由表。
//
//	app.Domain("admin.example.com", func(d *rise.Domain) {
//	    d.Get("/user", adminUserList)
//	})
//	app.Domain("*.example.com", func(d *rise.Domain) {   // 泛二级域名
//	    d.Get("/", tenantHome)
//	})
//
// 匹配优先级与 TP 一致（Route::checkDomain）：
//
//  1. 精确子域名      api.example.com
//  2. 泛三级          *.example.com  ← 命中 api.example.com
//  3. 泛二级          *              （www 除外，TP 里 www 视为裸域）
//  4. 完整 Host       作为兜底的默认域名组
//
// 「域名优先于路径」：只要命中了某个域名组，就只在那个组里找路由，
// 不会回退到默认组。这一点与 TP 不同——TP 会继续尝试默认组。
// 选择更严格的行为是因为：域名路由的意图就是「这个域名只提供这些接口」，
// 回退会让一个未注册的路径意外落到另一个域名的 handler 上。

// domainGroup 是一个域名下的独立路由表。
type domainGroup struct {
	name   string // 注册时的域名模式（可能含 *）
	tree   *radix.Tree
	mw     []Middleware
	routes []RouteInfo

	// 通配标记：由 * 占位的域名需要把实际 Host 传给 handler
	wildcard bool
	panName  string // 通配占位符名，如 "*.example.com" 里的 "example.com"
}

// Host 是域名路由的分组入口（对应 TP 的 Domain 对象）。
type Host struct {
	app   *App
	group *domainGroup
}

// Domain 注册一个域名路由组。
//
//	name 支持三种形态：
//	  "admin.example.com"  精确域名
//	  "*.example.com"      泛三级（匹配任意单层子域）
//	  "*"                  泛二级兜底
//
// 不带点号的名字会自动补上当前请求的根域名（与 TP 一致），
// 例如 Domain("admin", ...) 在 example.com 上等价于 admin.example.com。
// 但注册期拿不到请求，因此这里要求写完整域名——少一个隐式行为，
// 多一份可读性；需要短名可以用 DomainSuffix 显式指定根域名。
func (a *App) Domain(name string, fn func(*Host)) *Host {
	key := normalizeDomain(name)

	a.domOnce.Do(func() {
		a.domains = map[string]*domainGroup{}
	})

	a.domMu.Lock()
	g, ok := a.domains[key]
	if !ok {
		g = &domainGroup{
			name:     key,
			tree:     radix.New(),
			wildcard: strings.HasPrefix(key, "*"),
		}
		if g.wildcard && key != "*" {
			g.panName = strings.TrimPrefix(key, "*.")
		}
		a.domains[key] = g
	}
	a.domMu.Unlock()

	h := &Host{app: a, group: g}
	if fn != nil {
		fn(h)
	}
	return h
}

// DomainSuffix 注册域名时补全根域名，等价于 TP 的自动补 rootDomain。
//
//	app.DomainSuffix("example.com")
//	app.Domain("admin", fn)   // → admin.example.com
func (a *App) DomainSuffix(root string) *App {
	a.domMu.Lock()
	defer a.domMu.Unlock()
	a.domRoot = normalizeDomain(root)
	return a
}

// Middleware 给域名组追加中间件。
func (h *Host) Middleware(mw ...Middleware) *Host {
	h.group.mw = append(h.group.mw, mw...)
	return h
}

// Use 是 Middleware 的别名。
func (h *Host) Use(mw ...Middleware) *Host { return h.Middleware(mw...) }

// Get 在域名组内注册 GET 路由。
func (h *Host) Get(path string, fn Handler) *Route { return h.add(http.MethodGet, path, fn) }

// Post 在域名组内注册 POST 路由。
func (h *Host) Post(path string, fn Handler) *Route { return h.add(http.MethodPost, path, fn) }

// Put 在域名组内注册 PUT 路由。
func (h *Host) Put(path string, fn Handler) *Route { return h.add(http.MethodPut, path, fn) }

// Delete 在域名组内注册 DELETE 路由。
func (h *Host) Delete(path string, fn Handler) *Route { return h.add(http.MethodDelete, path, fn) }

// Any 在域名组内注册不区分方法的路由。
func (h *Host) Any(path string, fn Handler) *Route { return h.add("*", path, fn) }

func (h *Host) add(method, path string, fn Handler) *Route {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	g := h.group
	g.tree.Add(method, path, wrapHandler(fn, g.mw))

	// T2-C4：重复注册原地更新——与 App.add 同规则，内核 tree.Add 本是
	// 覆盖语义，routes 再追加会产生幻影记录
	for i := range g.routes {
		if g.routes[i].Method == method && g.routes[i].Path == path {
			g.routes[i] = RouteInfo{Method: method, Path: path}
			return &Route{app: h.app, idx: -1}
		}
	}
	g.routes = append(g.routes, RouteInfo{Method: method, Path: path})

	// 域名路由不出现在 app.routes 里（route:list 单独列），
	// 因此这里返回一个不绑定全局索引的 Route。
	return &Route{app: h.app, idx: -1}
}

// Names 返回已注册的域名（调试与 route:list 用）。
func (a *App) DomainNames() []string {
	a.domMu.Lock()
	defer a.domMu.Unlock()
	out := make([]string, 0, len(a.domains))
	for name := range a.domains {
		out = append(out, name)
	}
	return out
}

// DomainRoutes 返回某个域名下的路由（route:list 用）。
func (a *App) DomainRoutes(name string) []RouteInfo {
	a.domMu.Lock()
	defer a.domMu.Unlock()
	if g, ok := a.domains[normalizeDomain(name)]; ok {
		return append([]RouteInfo(nil), g.routes...)
	}
	return nil
}

// DomainRouteEntry 是带域名前缀的路由条目（route:list 展示用）。
type DomainRouteEntry struct {
	Domain string
	RouteInfo
}

// AllDomainRoutes 返回所有域名下的路由，按域名排序。
//
// route:list 用它把域名路由与普通路由一起展示——否则注册在域名组里
// 的路由在列表里完全看不到，排查「路由没生效」时会先怀疑注册失败。
func (a *App) AllDomainRoutes() []DomainRouteEntry {
	names := a.DomainNames()
	sort.Strings(names)

	var out []DomainRouteEntry
	for _, name := range names {
		for _, r := range a.DomainRoutes(name) {
			out = append(out, DomainRouteEntry{Domain: name, RouteInfo: r})
		}
	}
	return out
}

// ── 匹配 ──────────────────────────────────────────────────────────────

// matchDomain 按 Host 找出域名组，返回组、实际子域名与是否命中。
//
// 返回的 panDomain 是通配符占到的部分（`*.example.com` 访问
// `api.example.com` 时是 "api"），会被注入路由变量供 handler 读取。
// 泛二级 `*` 的 pan 取 subDomain 末段（TP 口径）：a.b.example.com
// 是 "b"，与 TP 的 Route::checkDomain 一致。
func (a *App) matchDomain(host string) (*domainGroup, string, bool) {
	a.domMu.Lock()
	defer a.domMu.Unlock()

	if len(a.domains) == 0 {
		return nil, "", false
	}

	host = normalizeDomain(host)
	if host == "" {
		return nil, "", false
	}

	// 1. 精确匹配（含完整 Host 与精确子域名）
	if g, ok := a.domains[host]; ok {
		return g, "", true
	}

	// 把 host 按 . 切开，用于泛域名匹配
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return nil, "", false
	}

	// 2. 泛子域名：*.example.com 匹配 api.example.com
	//
	// 严格只吃一层：a.b.example.com 不应命中 *.example.com。
	// 做法是从第二段起拼出后缀，只有「通配恰好占一段」时才命中，
	// 因此 *.co.uk 这类两级后缀也能正确工作。
	suffix := strings.Join(labels[1:], ".")
	if g, ok := a.domains["*."+suffix]; ok {
		return g, labels[0], true
	}

	// 3. 泛二级：* 匹配任意 host。pan 与 www 判定按 TP 口径
	// （Route::checkDomain）：subDomain 是 host 去掉末两段（根域按 2 段
	// 假设，TP 的 url_domain_root 配置本框架未提供），pan 取其末段即
	// labels[len-3]；该段为 www 时整体跳过——TP 把 www 结尾的子域与
	// 裸域等价看待。此前取最左段且只判 labels[0] != "www"：4 段 host 下
	// a.b.example.com 的 pan 是 a（TP 是 b），a.www.example.com 会误命中。
	if len(labels) > 2 && labels[len(labels)-3] != "www" {
		if g, ok := a.domains["*"]; ok {
			return g, labels[len(labels)-3], true
		}
	}

	// 4. www 等价的兜底：www.example.com 也尝试 example.com
	if labels[0] == "www" {
		if g, ok := a.domains[strings.Join(labels[1:], ".")]; ok {
			return g, "", true
		}
	}

	return nil, "", false
}

// matchInDomain 在域名组内匹配路由。
func (a *App) matchInDomain(g *domainGroup, method, path string) (Handler, map[string]string, bool) {
	hv, vars, ok := g.tree.Match(method, path)
	if !ok {
		return nil, nil, false
	}
	h, ok := hv.(Handler)
	if !ok {
		return nil, nil, false
	}
	return h, vars, true
}

// allowedInDomain 返回该域名组内某路径允许的方法（405 用）。
func (a *App) allowedInDomain(g *domainGroup, path string) []string {
	return g.tree.Allowed(path)
}

// normalizeDomain 统一域名写法：小写、去掉端口与尾部点。
//
// 去掉端口是必须的：Host 头常带 :8080，而注册时写的是不带端口的域名。
// 不去掉的话开发环境（localhost:8000）注册的域名永远匹配不上。
func normalizeDomain(name string) string {
	name = strings.TrimSpace(strings.ToLower(name))
	name = strings.TrimSuffix(name, ".")

	if host, _, err := net.SplitHostPort(name); err == nil {
		return host
	}
	// 没有端口时原样返回；形如 "8000" 的纯数字不当域名
	return name
}

// panDomainVarsKey 是通配域名注入的变量名。
const panDomainVarsKey = "pan_domain"

// applyDomainVars 把通配域名注入路由变量。
func applyDomainVars(vars map[string]string, pan string) map[string]string {
	if pan == "" {
		return vars
	}
	if vars == nil {
		vars = map[string]string{}
	}
	vars[panDomainVarsKey] = pan
	return vars
}

// PanDomain 返回通配域名命中的部分（对应 TP 的 $request->panDomain()）。
//
//	Domain("*.example.com", ...) 收到 api.example.com 请求时返回 "api"
func (c *Context) PanDomain() string { return c.Param(panDomainVarsKey) }
