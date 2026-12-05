package rise

import (
	"reflect"
	"strings"
	"unicode"
)

var errorType = reflect.TypeOf((*error)(nil)).Elem()
var contextType = reflect.TypeOf((*Context)(nil))

// controllerSkip 是控制器的保留方法名，不参与路由注册。
var controllerSkip = map[string]bool{
	"Initialize": true,
	"Middleware": true,
	"NotFound":   true,
}

// Controller 扫描控制器方法并注册路由（对应 ThinkPHP 的 Route::controller）。
//
// 注册期完成全部方法查找与签名判定，运行期不再做类型检查，
// 但仍需 reflect.Value.Call 执行调用——这是 M0 要验证的核心权衡（见 docs/m0-review.md）。
//
//	app.Controller("/user", &UserController{})
//	GET|POST /user/index  →  Index()
//	GET|POST /user/read   →  Read()
func (a *App) Controller(prefix string, ctl any) []string {
	v := reflect.ValueOf(ctl)
	t := v.Type()
	prefix = strings.TrimRight(prefix, "/")

	var registered []string
	for i := 0; i < t.NumMethod(); i++ {
		m := t.Method(i)
		if controllerSkip[m.Name] {
			continue
		}
		h, ok := methodHandler(v.Method(i), m.Type)
		if !ok {
			continue
		}
		action := snakeCase(m.Name)
		path := prefix + "/" + action
		a.tree.Add("*", path, h)
		registered = append(registered, path)

		// Index 同时挂在分组根路径上，与 ThinkPHP 的默认操作一致
		if m.Name == "Index" {
			a.tree.Add("*", prefix, h)
			registered = append(registered, prefix)
		}
	}
	return registered
}

// methodHandler 根据方法签名生成统一的 Handler。
// 支持四种签名：
//
//	func (ctl *X) A(c *rise.Context) (any, error)
//	func (ctl *X) B(c *rise.Context) any
//	func (ctl *X) C(c *rise.Context) error
//	func (ctl *X) D(c *rise.Context)
func methodHandler(mv reflect.Value, mt reflect.Type) (Handler, bool) {
	if mt.NumIn() != 2 || mt.In(1) != contextType {
		return nil, false
	}

	switch mt.NumOut() {
	case 0:
		return func(c *Context) (any, error) {
			mv.Call([]reflect.Value{reflect.ValueOf(c)})
			return nil, nil
		}, true

	case 1:
		if mt.Out(0) == errorType {
			return func(c *Context) (any, error) {
				out := mv.Call([]reflect.Value{reflect.ValueOf(c)})
				if !out[0].IsNil() {
					return nil, out[0].Interface().(error)
				}
				return nil, nil
			}, true
		}
		return func(c *Context) (any, error) {
			out := mv.Call([]reflect.Value{reflect.ValueOf(c)})
			return out[0].Interface(), nil
		}, true

	case 2:
		if mt.Out(1) == errorType {
			return func(c *Context) (any, error) {
				out := mv.Call([]reflect.Value{reflect.ValueOf(c)})
				var err error
				if !out[1].IsNil() {
					err = out[1].Interface().(error)
				}
				return out[0].Interface(), err
			}, true
		}
	}
	return nil, false
}

// snakeCase 把 Go 导出方法名转成 URL 片段（与 url_convert 行为一致）。
//
//	Index     → index
//	UserInfo  → user_info
func snakeCase(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 4)
	for i, r := range s {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
