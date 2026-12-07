package rise

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/baibanser/risego-framework/config"
)

// 本文件实现 ThinkPHP 的两项 URL 约定：
//
//  1. 伪静态后缀（url_html_suffix）：/index/user/read/id/1.html 与不带后缀等价
//  2. 多模块自动解析：/模块/控制器/操作/参数/值 自动分发到对应 handler
//
// 两者都在「路由匹配之前」完成，因此显式注册的路由永远优先——
// 这与 TP 的「先查路由规则，没命中才走模块解析」顺序一致。

// 默认配置值（对应 ThinkPHP 的 convention.php）。
const (
	defaultModule         = "index"
	defaultController     = "Index"
	defaultAction         = "index"
	defaultHTMLSuffix     = "html"
	legacyModuleSeparator = "/"
)

// URL 相关的默认配置项名，供 config 读取。
const (
	cfgURLHTMLSuffix     = "app.url_html_suffix"
	cfgURLConvert        = "app.url_convert"
	cfgDefaultModule     = "app.default_module"
	cfgDefaultController = "app.default_controller"
	cfgDefaultAction     = "app.default_action"
	cfgDenyModuleList    = "app.deny_module_list"
	cfgEmptyController   = "app.empty_controller"
	cfgAppMultiModule    = "app.app_multi_module"
	cfgURLCommonParam    = "app.url_common_param"
	cfgURLRouteMust      = "app.url_route_must"
)

// stripSuffix 剥离伪静态后缀，返回用于匹配的路径。
//
// 三态语义与 ThinkPHP 的 Request::path() 完全一致：
//
//	url_html_suffix = false  → 禁止伪静态，路径原样返回
//	url_html_suffix = "html" → 只剥离 .html（多个用 "html|shtml" 分隔）
//	url_html_suffix = ""     → 允许任意后缀，剥离最后一个扩展名
//
// 注意最后一条容易误解：「空字符串」不是「不处理」，而是「任何后缀都接受」。
// TP 文档里 `'url_html_suffix' => ”` 的意思是「允许任意后缀访问」。
func stripSuffix(p, suffix string, enabled bool) string {
	if !enabled || p == "" || p == "/" {
		return p
	}

	// 找到最后一个扩展名
	dot := strings.LastIndexByte(p, '.')
	if dot < 0 || dot < strings.LastIndexByte(p, '/') {
		// 没有扩展名，或者点出现在最后一段之前（如 /a.b/c）
		return p
	}
	ext := p[dot+1:]
	if ext == "" {
		return p
	}

	switch suffix {
	case "":
		// 允许任意后缀
		return p[:dot]
	default:
		for _, allow := range strings.Split(suffix, "|") {
			if strings.EqualFold(strings.TrimSpace(allow), ext) {
				return p[:dot]
			}
		}
		return p
	}
}

// moduleRequest 是一次多模块解析的结果。
type moduleRequest struct {
	Module     string
	Controller string // 已按 url_convert 处理（小写或原样）
	Action     string
	Params     map[string]string // 参数/值 对
	Path       string            // 扣除模块路径后的剩余路径
}

// parseModulePath 把 /module/controller/action/param/value 拆成结构。
//
// 返回的 Controller 已经过 url_convert 处理：
//
//	url_convert = true  → "user_info" 保持小写，由注册表按 snake_case 查找
//	url_convert = false → "UserInfo" 原样保留
//
// 参数对解析与 TP 一致：路径里剩下的部分按「键/值」成对切分，
// 奇数个时最后一个视为无值参数（值为空串）。
func parseModulePath(p string, convert bool, defModule, defController, defAction string) moduleRequest {
	segs := splitPath(p)

	req := moduleRequest{Params: map[string]string{}}

	// 模块
	if len(segs) > 0 {
		req.Module = strings.ToLower(segs[0])
		segs = segs[1:]
	}
	if req.Module == "" {
		req.Module = defModule
	}

	// 控制器
	if len(segs) > 0 {
		req.Controller = segmentsToName(segs[0], convert)
		segs = segs[1:]
	}
	if req.Controller == "" {
		req.Controller = segmentsToName(defController, convert)
	}

	// 操作
	if len(segs) > 0 {
		req.Action = segs[0]
		segs = segs[1:]
	}
	if req.Action == "" {
		req.Action = defAction
	}

	// 参数/值 对
	for i := 0; i < len(segs); i += 2 {
		key := segs[i]
		val := ""
		if i+1 < len(segs) {
			val = segs[i+1]
		}
		req.Params[key] = val
	}

	// 剩余路径：/module/controller/action，供路由注册表查找
	req.Path = "/" + strings.Join([]string{
		req.Module, req.Controller, req.Action,
	}, "/")

	return req
}

// splitPath 按 / 切分并去掉空段，同时做基础的安全过滤。
func splitPath(p string) []string {
	p = strings.Trim(p, "/")
	if p == "" {
		return nil
	}

	raw := strings.Split(p, legacyModuleSeparator)
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		// 去掉标签与路径穿越：TP 用 strip_tags，这里再加上 .. 与 null 字节
		s = sanitizeSegment(s)
		if s == "" {
			continue
		}
		out = append(out, s)
	}
	return out
}

// sanitizeSegment 过滤单个路径段。
//
// 为什么需要它：模块/控制器/操作名会被拼进注册表查找键。
// 不过滤的话，`/index/..%2f..%2fetc` 之类的输入可以让查找键变得可控，
// 虽然最终只是查表不会执行代码，但会污染日志且难以排查。
func sanitizeSegment(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	// 去掉 HTML 标签片段
	if strings.ContainsAny(s, "<>") {
		s = strings.Trim(s, "<>/")
	}
	if s == "." || s == ".." {
		return ""
	}
	if strings.ContainsRune(s, 0) {
		return ""
	}
	return s
}

// segmentsToName 把 URL 段转成控制器名。
//
//	url_convert = true：user_info → user_info（保持 snake_case，查表时再转）
//	url_convert = false：UserInfo → UserInfo（原样）
func segmentsToName(s string, convert bool) string {
	if s == "" {
		return ""
	}
	if convert {
		return strings.ToLower(s)
	}
	return s
}

// moduleRoutePath 生成注册键。
//
// 注册侧（route:gen 生成的代码）与解析侧必须用同一套规则，
// 否则会出现「路由已注册但访问 404」——因此两边都调用这个函数。
//
// 任一参数为空时自动略过（action 为空表示「控制器根」）。
func moduleRoutePath(module, controller, action string) string {
	segs := make([]string, 0, 3)
	for _, s := range []string{module, controller, action} {
		if s != "" {
			segs = append(segs, strings.ToLower(s))
		}
	}
	if len(segs) == 0 {
		return "/"
	}
	return "/" + strings.Join(segs, "/")
}

// isDefaultCombo 判断是否是「默认模块 + 默认控制器 + 默认操作」。
func isDefaultCombo(req moduleRequest, pol urlPolicy) bool {
	return strings.EqualFold(req.Module, pol.defaultModule) &&
		strings.EqualFold(req.Controller, segmentsToName(pol.defaultController, pol.convert)) &&
		strings.EqualFold(req.Action, pol.defaultAction)
}

// ── 与 App 的集成 ─────────────────────────────────────────────────────

// urlPolicy 缓存从配置读出的 URL 策略，避免每次请求都查配置树。
type urlPolicy struct {
	htmlSuffixEnabled bool
	htmlSuffix        string
	convert           bool
	multiModule       bool
	defaultModule     string
	defaultController string
	defaultAction     string
	denyModules       map[string]bool
}

// currentURLPolicy 返回 URL 策略，首次调用后缓存。
//
// 不做缓存的话每个请求要走 7 次配置树查找（每次都要切分点路径），
// 而配置在 Boot 之后就不再变化——这笔开销纯属浪费。
func (a *App) currentURLPolicy() urlPolicy {
	a.urlPolOnce.Do(func() {
		a.urlPol = computeURLPolicy(a.Config())
	})
	return a.urlPol
}

// computeURLPolicy 从配置树算出 URL 策略。
func computeURLPolicy(cfg *config.Config) urlPolicy {
	pol := urlPolicy{
		// 默认启用 html 后缀（与 TP 默认值一致）
		htmlSuffixEnabled: true,
		htmlSuffix:        cfg.String(cfgURLHTMLSuffix, defaultHTMLSuffix),
		convert:           cfg.Bool(cfgURLConvert, true),
		multiModule:       cfg.Bool(cfgAppMultiModule, true),
		defaultModule:     cfg.String(cfgDefaultModule, defaultModule),
		defaultController: cfg.String(cfgDefaultController, defaultController),
		defaultAction:     cfg.String(cfgDefaultAction, defaultAction),
		denyModules:       map[string]bool{},
	}

	// url_html_suffix = false 表示禁止伪静态
	if v, ok := cfg.Get(cfgURLHTMLSuffix); ok {
		if b, isBool := v.(bool); isBool && !b {
			pol.htmlSuffixEnabled = false
		}
	}

	// deny_module_list 默认 ["common"]
	if raw, ok := cfg.Get(cfgDenyModuleList); ok {
		for _, m := range toStringSlice(raw) {
			pol.denyModules[strings.ToLower(m)] = true
		}
	}
	if len(pol.denyModules) == 0 {
		pol.denyModules["common"] = true
	}

	return pol
}

// normalizeRequestPath 在路由匹配前把请求路径规范化：
// 剥离伪静态后缀。返回用于匹配的路径。
//
// 快速路径：路径里没有点号就不可能有后缀，直接返回。
// 这条分支覆盖绝大多数请求（API 路径通常不带点），省掉一次策略读取。
func (a *App) normalizeRequestPath(p string) string {
	if strings.IndexByte(p, '.') < 0 {
		return p
	}
	pol := a.currentURLPolicy()
	return stripSuffix(p, pol.htmlSuffix, pol.htmlSuffixEnabled)
}

// deniedByFirstSegment 判断路径的第一段是否是拒绝访问的模块。
//
// 必须在路由匹配之前调用，而不是只在模块回退解析时判断：
// 否则「显式注册了 /common/xxx」就能绕过 deny_module_list，
// 而 common 恰恰是最常见的共享代码目录（TP 里它根本不参与 URL 路由）。
func (a *App) deniedByFirstSegment(p string) bool {
	pol := a.currentURLPolicy()
	if !pol.multiModule || len(pol.denyModules) == 0 {
		return false
	}

	// 快速路径：只有 /common/... 这类才可能是拒绝模块。
	// 直接按首段比对，避免 splitPath 的分片分配。
	rest := strings.TrimPrefix(p, "/")
	first := rest
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		first = rest[:i]
	}
	return pol.denyModules[strings.ToLower(first)]
}

// moduleHandler 用多模块规则解析路径，返回它对应的 handler。
//
// 解析顺序（与 TP 一致）：
//
//  1. 模块在 deny_module_list 里 → 404（不泄漏内部模块存在）
//  2. 按 /模块/控制器/操作 查找
//  3. 未命中时再按「去掉模块前缀」的 /控制器/操作 查找——
//     这是因为本框架的 route:gen 生成的是 /user/read 这种无模块路径，
//     而用户手写 URL 时习惯带模块（/index/user/read）。两种都能работать。
func (a *App) moduleHandler(p, method string) (Handler, map[string]string, bool) {
	pol := a.currentURLPolicy()
	if !pol.multiModule {
		return nil, nil, false
	}

	req := parseModulePath(p, pol.convert, pol.defaultModule, pol.defaultController, pol.defaultAction)

	if pol.denyModules[req.Module] {
		return nil, nil, false
	}

	// 候选注册键。按「越具体越先试」排列：
	//
	//   /index/user/read   带模块前缀（手写 URL 的常见形态）
	//   /user/read         无模块前缀（route:gen 生成的形态）
	//   /user              控制器根（Index 方法映射到控制器根路径）
	//   /                  默认模块 + 默认控制器 + 默认操作
	//
	// 最后两项是 ThinkPHP 的隐含约定：User 控制器的 Index 方法
	// 同时挂在 /user 与 /user/index 上，而首页挂在 /。
	candidates := []string{
		moduleRoutePath(req.Module, req.Controller, req.Action),
		moduleRoutePath("", req.Controller, req.Action),
		moduleRoutePath("", req.Controller, ""),
	}

	// 默认模块/控制器/操作的组合等价于根路径
	if isDefaultCombo(req, pol) {
		candidates = append(candidates, "/")
	}

	for _, key := range candidates {
		// 先用真实方法匹配（405 语义与主路径一致），GET 作为 TP 兼容兜底
		// —— TP 的多模块调度本来就不区分读写方法。HEAD 由内核 Match
		// 自动回退 GET（Y7），这里不再把 HEAD 排除在兜底之外。
		hv, _, found := a.tree.Match(method, key)
		if !found && method != http.MethodGet {
			hv, _, found = a.tree.Match(http.MethodGet, key)
		}
		if !found {
			continue
		}
		h, ok := hv.(Handler)
		if !ok {
			continue
		}

		// 参数注入：把 /id/1/name/x 变成 {id: "1", name: "x"}
		vars := make(map[string]string, len(req.Params)+3)
		for k, v := range req.Params {
			vars[k] = v
		}
		vars["module"] = req.Module
		vars["controller"] = req.Controller
		vars["action"] = req.Action

		return h, vars, true
	}

	return nil, nil, false
}

// toStringSlice 把配置值转成字符串切片。
func toStringSlice(v any) []string {
	switch x := v.(type) {
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			out = append(out, fmt.Sprint(item))
		}
		return out
	case string:
		if x == "" {
			return nil
		}
		return strings.Split(x, ",")
	}
	return nil
}
