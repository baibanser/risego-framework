package orm

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
)

// 本文件实现查询范围（对应 ThinkPHP 的 scope 命名范围与 search 搜索器）。
//
// TP 的用法：
//
//	$user->scope('active')->select();            // 或 $user->active()
//	$user->scope('recent,active')->select();     // 逗号分隔
//	$user->withSearch(['name','status'], $data); // 搜索器
//
// Go 里没有 __call，因此写成显式的两个入口：
//
//	orm.Of[User](conn).Scope("active").Select()
//	orm.Of[User](conn).Scope("recent,published").Select()
//	orm.Of[User](conn).Search(map[string]string{"name": "tom"}).Select()
//
// 模型上的定义方式（方法名约定，与 TP 一致）：
//
//	func (u *User) ScopeActive(q *orm.Model[User]) *orm.Model[User] {
//	    return q.Where("status", 1)
//	}
//
//	func (u *User) SearchName(q *orm.Model[User], v string) *orm.Model[User] {
//	    if v == "" { return q }
//	    return q.WhereLike("name", "%"+v+"%")
//	}
//
// 为什么方法要返回 *Model：Go 的链式调用依赖返回值。
// TP 是原地修改 $this 后返回 $this，这里必须显式接收返回值——
// 忘了接的话条件会丢，所以约定「一定要 return」并在文档里强调。

// scopeMethodPrefix 是范围方法名前缀（Scope + 首字母大写的范围名）。
const scopeMethodPrefix = "Scope"

// searchMethodPrefix 是搜索器方法名前缀（Search + 首字母大写的字段名）。
const searchMethodPrefix = "Search"

// Scope 应用一个或多个命名范围（对应 ThinkPHP 的 scope）。
//
// 名称用逗号分隔：Scope("recent,active")。
//
// 需要传参时用 ScopeArgs：
//
//	orm.Of[Article](conn).ScopeArgs("byAuthor", int64(7)).Select()
//
// 与 TP 的差异：这里是**立即执行**，而不是先记下来等到查询时再跑。
// 原因：Scope 返回的是新的 Model，调用方链式接住返回值即可；
// 若延后到 Select 执行，Model 的方法集里没有可变的「当前查询」
// 可以替换，只能靠副作用改内部字段，反而更脆弱。
//
// 找不到对应方法时把错误记在模型上，由下一个执行方法（Select/Count/…）
// 返回——链式 API 没法就地返回 error。
func (m *Model[T]) Scope(names string) *Model[T] {
	return m.ScopeArgs(names)
}

// ScopeArgs 带参数地应用命名范围（对应 TP 的 scope($name, ...$args)）。
//
// 范围方法签名：
//
//	func (a *Article) ScopeByAuthor(q *orm.Model[Article], id int64) *orm.Model[Article]
func (m *Model[T]) ScopeArgs(name string, args ...any) *Model[T] {
	out := m
	for _, n := range splitNames(name) {
		next, err := applyScope(out, n, args)
		if err != nil {
			out.withScopeErr(err)
			return out
		}
		out = next
	}
	return out
}

// Search 用数据驱动的条件搜索（对应 ThinkPHP 的 withSearch）。
//
// 只处理「模型上有对应 SearchXxx 方法」的键，与 TP 一致——
// 查询参数里常有 page、sort 这类无关字段，不该报错：
//
//	orm.Of[User](conn).Search(c.Query()).Paginate(1, 15)
//
// 值统一按字符串传入：HTTP 参数本来就是字符串，
// 需要数字/时间时在搜索器内部自己转换，比框架猜类型更可靠。
func (m *Model[T]) Search(data map[string]string) *Model[T] {
	out := m
	for field, value := range data {
		next, err := applySearch(out, field, value, data)
		if err != nil {
			out.withScopeErr(err)
			return out
		}
		out = next
	}
	return out
}

// withScopeErr 记录范围执行错误。
func (m *Model[T]) withScopeErr(err error) *Model[T] {
	m.scopeErr = err
	return m
}

// checkScopeErr 在执行查询前检查范围错误。
func (m *Model[T]) checkScopeErr() error { return m.scopeErr }

// applyScope 调用模型上的 ScopeXxx 方法。
//
// 方法签名必须是：
//
//	func (x *T) ScopeName(q *Model[T]) *Model[T]                          // 无参
//	func (x *T) ScopeName(q *Model[T], a int64) *Model[T]                // 单参数
func applyScope[T any](m *Model[T], name string, args []any) (*Model[T], error) {
	method := scopeMethodPrefix + camelFirst(name)

	fn := findScopeMethod[T](method)
	if fn == nil {
		return m, fmt.Errorf("orm: scope %q not found (expected method %s on the model)", name, method)
	}

	out, err := fn(m, args)
	if err != nil {
		return m, fmt.Errorf("orm: scope %q: %w", name, err)
	}
	return out, nil
}

// applySearch 调用模型上的 SearchXxx 方法。
func applySearch[T any](m *Model[T], field, value string, all map[string]string) (*Model[T], error) {
	method := searchMethodPrefix + camelFirst(field)

	fn := findSearchMethod[T](method)
	if fn == nil {
		// 与 TP 一致：没有对应搜索器时静默跳过（查询参数里常有无关字段）
		return m, nil
	}
	return fn(m, value, all), nil
}

// ── 反射缓存 ──────────────────────────────────────────────────────────

// scopeFn 是范围方法的调用封装。args 为空表示无参范围。
type scopeFn[T any] func(*Model[T], []any) (*Model[T], error)

// searchFn 是搜索器方法的调用封装。
type searchFn[T any] func(*Model[T], string, map[string]string) *Model[T]

// 反射查方法很贵（每次都要遍历方法集），而范围名是固定的，
// 因此按 (模型类型, 方法名) 缓存。sync.Map 是因为并发读多写少。
var (
	scopeCache  sync.Map // map[string]scopeFn[any]  —— 见下，实际存 any
	searchCache sync.Map
)

// findScopeMethod 查找并缓存 ScopeXxx。
func findScopeMethod[T any](method string) scopeFn[T] {
	var zero T
	key := reflect.TypeOf(zero).String() + "." + method

	if v, ok := scopeCache.Load(key); ok {
		fn, _ := v.(scopeFn[T])
		return fn
	}

	fn := buildScopeFn[T](method)
	scopeCache.Store(key, fn)
	return fn
}

// buildScopeFn 用反射把 ScopeXxx 包成统一签名。
//
// 方法集的第一个参数是接收者，第二个必须是 *Model[T]，其余是范围参数。
// 参数类型按调用方传入的实际类型做 assignable 校验，不匹配就报错——
// 静默零值会让「传错参数」变成「条件永远不成立」，很难查。
func buildScopeFn[T any](method string) scopeFn[T] {
	var zero T
	mt := reflect.TypeOf(&zero)
	ref, ok := mt.MethodByName(method)
	if !ok {
		return nil
	}

	ft := ref.Type
	modelPtr := reflect.TypeOf((*Model[T])(nil))
	if ft.NumIn() < 2 || ft.NumOut() != 1 || ft.In(1) != modelPtr || ft.Out(0) != modelPtr {
		return nil
	}

	return func(m *Model[T], args []any) (*Model[T], error) {
		// 期望的参数个数 = 总入参 - 接收者 - 查询对象
		want := ft.NumIn() - 2
		if len(args) != want {
			return nil, fmt.Errorf("expects %d argument(s), got %d", want, len(args))
		}

		vals := make([]reflect.Value, 0, ft.NumIn())
		vals = append(vals, reflect.ValueOf(&zero), reflect.ValueOf(m))

		for i, a := range args {
			at := ft.In(i + 2)
			av := reflect.ValueOf(a)
			if a == nil {
				vals = append(vals, reflect.Zero(at))
				continue
			}
			if !av.Type().AssignableTo(at) {
				// 允许 int → int64 这类数值转换，避免调用方被类型细节绊住
				if av.Type().ConvertibleTo(at) && isNumericKind(at.Kind()) {
					av = av.Convert(at)
				} else {
					return nil, fmt.Errorf("argument %d: cannot use %s as %s",
						i+1, av.Type(), at)
				}
			}
			vals = append(vals, av)
		}

		out := ref.Func.Call(vals)
		return out[0].Interface().(*Model[T]), nil
	}
}

// isNumericKind 判断是否是数值类型（用于宽松的数值转换）。
func isNumericKind(k reflect.Kind) bool {
	switch k {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	}
	return false
}

func findSearchMethod[T any](method string) searchFn[T] {
	var zero T
	key := reflect.TypeOf(zero).String() + "." + method

	if v, ok := searchCache.Load(key); ok {
		fn, _ := v.(searchFn[T])
		return fn
	}

	fn := buildSearchFn[T](method)
	searchCache.Store(key, fn)
	return fn
}

func buildSearchFn[T any](method string) searchFn[T] {
	var zero T
	mt := reflect.TypeOf(&zero)
	ref, ok := mt.MethodByName(method)
	if !ok {
		return nil
	}

	// 签名：func (x *T) SearchX(q *Model[T], value string, all map[string]string) *Model[T]
	ft := ref.Type
	if ft.NumIn() != 4 || ft.NumOut() != 1 {
		return nil
	}

	modelPtr := reflect.TypeOf((*Model[T])(nil))
	strType := reflect.TypeOf("")
	mapType := reflect.TypeOf(map[string]string{})

	if ft.In(1) != modelPtr || ft.In(2) != strType || ft.In(3) != mapType || ft.Out(0) != modelPtr {
		return nil
	}

	return func(m *Model[T], value string, all map[string]string) *Model[T] {
		out := ref.Func.Call([]reflect.Value{
			reflect.ValueOf(&zero),
			reflect.ValueOf(m),
			reflect.ValueOf(value),
			reflect.ValueOf(all),
		})
		return out[0].Interface().(*Model[T])
	}
}

// splitNames 切分逗号分隔的范围名。
func splitNames(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// camelFirst 把 "active" / "active_users" 转成 "Active" / "ActiveUsers"。
func camelFirst(s string) string {
	if s == "" {
		return s
	}
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == '_' || r == '-' || r == ' '
	})
	var b strings.Builder
	for _, p := range parts {
		if p == "" {
			continue
		}
		b.WriteString(strings.ToUpper(p[:1]))
		b.WriteString(p[1:])
	}
	return b.String()
}
