package rise

import (
	"fmt"
	"reflect"
	"strings"
	"unicode"
)

// verbPrefixes 是动作方法名的 HTTP 动词前缀。
// GetXxx/PostXxx/... 只注册对应动词；其余导出方法注册全部动词。
var verbPrefixes = map[string]string{
	"Get":    "GET",
	"Post":   "POST",
	"Put":    "PUT",
	"Delete": "DELETE",
	"Patch":  "PATCH",
	"Any":    "*",
}

var (
	ctxType   = reflect.TypeOf((*Context)(nil))
	anyType   = reflect.TypeOf((*any)(nil)).Elem()
	errorType = reflect.TypeOf((*error)(nil)).Elem()
)

// Bind 把控制器的方法批量注册到路径前缀下（对应 TP 的控制器绑定——
// Route::bind + 控制器动作的 Go 等价物）。
//
//	type Blog struct{ ... }
//
//	func (b *Blog) Read(c *rise.Context) (any, error)    // 任意动词 /blog/read
//	func (b *Blog) GetList(c *rise.Context) (any, error) // GET /blog/list
//	func (b *Blog) PostSave(c *rise.Context) (any, error)// POST /blog/save
//	func (b *Blog) Get(c *rise.Context) (any, error)     // GET /blog（动词不带动作名）
//
//	app.Bind("/blog", &Blog{})
//
// 规则：
//   - 动作方法签名必须是 func(*Context) (any, error)；带 *Context 参数
//     但签名不符的方法启动期 panic（绑定发生在装配时，错误的签名等到
//     线上第一次请求才发现就晚了）；不带 *Context 的辅助方法被忽略，
//     不影响控制器实现 fmt.Stringer 之类的接口；
//   - 动作名转 snake_case 作为路径段（UserInfo → /prefix/user_info），
//     与 TP 的 URL 习惯一致；
//   - 路由自动命名为「前缀末段.动作名」（blog.read），可直接
//     app.URL("blog.read") 反查——与 Resource 的命名规则相同；
//   - 自动命名撞车（同名已存在）时保留先注册的，不覆盖；
//   - 控制器须传指针：值的方法集拿不到指针接收者方法，用户会莫名
//     少路由，宁可直接 panic 提示。
func (a *App) Bind(prefix string, controller any) {
	prefix = normalizeBindPrefix(prefix)

	v := reflect.ValueOf(controller)
	t := v.Type()
	if t.Kind() != reflect.Ptr || t.Elem().Kind() != reflect.Struct {
		panic(fmt.Sprintf("rise: Bind(%q) 需要结构体指针，得到 %s", prefix, t))
	}

	group := bindGroup(prefix)
	for i := 0; i < t.NumMethod(); i++ {
		m := t.Method(i)
		ft := m.Type // In(0) 是接收者，动作参数从 In(1) 起

		if !takesContext(ft) {
			continue // 辅助方法（Stringer 等），不是动作
		}
		if !isBindHandler(ft) {
			panic(fmt.Sprintf("rise: Bind(%q) 方法 %s.%s 签名必须是 func(*Context) (any, error)，得到 %s",
				prefix, t.Elem().Name(), m.Name, ft))
		}

		method, action := splitBindAction(m.Name)
		// 方法值的动态类型是未命名函数类型，不能直接断言成 Handler，
		// 先断言到原始函数形态再显式转换。
		raw := v.Method(i).Interface().(func(*Context) (any, error))
		handler := Handler(raw)
		path := prefix
		if action != "" {
			path = prefix + "/" + camelToSnake(action)
		}
		r := a.add(method, path, handler)
		if action != "" {
			name := group + "." + camelToSnake(action)
			if _, taken := a.names[name]; !taken {
				r.Name(name)
			}
		}
	}
}

// takesContext 判断方法（含接收者）是否带 *Context 参数。
func takesContext(t reflect.Type) bool {
	for i := 1; i < t.NumIn(); i++ {
		if t.In(i) == ctxType {
			return true
		}
	}
	return false
}

// isBindHandler 校验动作方法的精确签名：
// func(接收者, *Context) (any, error)。
func isBindHandler(t reflect.Type) bool {
	return t.NumIn() == 2 && t.In(1) == ctxType &&
		t.NumOut() == 2 && t.Out(0) == anyType && t.Out(1) == errorType
}

// splitBindAction 拆出动词与动作名。
//
//	GetList → ("GET", "List")；Read → ("*", "Read")
//	Get    → ("GET", "")（动词挂前缀根路径）
func splitBindAction(name string) (method, action string) {
	for p, m := range verbPrefixes {
		if name == p {
			return m, ""
		}
		if strings.HasPrefix(name, p) && len(name) > len(p) &&
			unicode.IsUpper(rune(name[len(p)])) {
			return m, name[len(p):]
		}
	}
	return "*", name
}

// normalizeBindPrefix 规范化前缀：以 / 开头、不以 / 结尾。
func normalizeBindPrefix(p string) string {
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return strings.TrimSuffix(p, "/")
}

// bindGroup 取前缀末段作为路由命名的组名。
func bindGroup(prefix string) string {
	seg := strings.TrimPrefix(prefix, "/")
	if seg == "" {
		return "root"
	}
	return seg
}

// camelToSnake 驼峰转 snake_case（UserInfo → user_info）。
func camelToSnake(s string) string {
	var b strings.Builder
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
