// Package thinktpl 把 ThinkPHP 模板语法编译成 html/template。
//
//	engine := thinktpl.New("view")
//	html, err := engine.Render("index/index", map[string]any{"name": "张三"})
//
// 设计取舍：不自己写渲染引擎，而是编译成 html/template。
// 自动转义、嵌套模板、include 全都是现成的，这里只保证「编译产物语义等价」。
package thinktpl

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"html/template"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FuncMap 返回编译后模板可用的函数。
func FuncMap() template.FuncMap {
	return template.FuncMap{
		"get":      Get,
		"add1":     func(i int) int { return i + 1 },
		"dflt":     defaultOf,
		"md5":      md5Of,
		"upper":    strings.ToUpper,
		"lower":    strings.ToLower,
		"trim":     strings.TrimSpace,
		"raw":      rawHTML,
		"date":     formatDate,
		"join":     joinOf,
		"len":      lenOf,
		"str":      strOf,
		"num":      numOf,
		"is_empty": isEmptyOf,
		"seq":      seqOf,
		"slice":    sliceOf,
		"add":      func(a, b int) int { return a + b },

		// 判断类标签用的辅助函数。放在模板函数表里而不是直接拼
		// Go 表达式，是因为模板层的容错要求不同：类型不匹配时应判定
		// 为 false 而不是让整页 500。
		"is_in":      isInOf,
		"is_between": isBetweenOf,
		"is_present": isPresentOf,
		"is_defined": isDefinedOf,
		"str_eq":     strEqOf,

		// {url} 标签的生成函数。路由表在框架层（thinktpl 不能反向
		// import，否则循环依赖），所以走可注入的 builder。
		"url": urlOf,
	}
}

// ── URL 生成（{url} 标签的后端）─────────────────────────────────────

// urlMu 保护 urlBuilder 的读写。
var urlMu sync.RWMutex

// urlBuilder 是 {url} 标签的路由生成函数，由框架层注入（app.URL 的适配）。
//
// 包级注入是刻意取舍：builder 必须绑定具体 App 的路由表，而 thinktpl
// 是被 rise 依赖的底层包，不能反过来持有 App。多 App 并存的场景
// （测试）后 Boot 的会覆盖前一个——与 rise.Default() 的语义一致。
var urlBuilder func(name string, params map[string]any) string

// SetURLBuilder 注入 {url} 标签的路由生成函数。框架 Boot 时自动调用，
// 独立使用 thinktpl 时可手动注入自己的实现。
func SetURLBuilder(f func(name string, params map[string]any) string) {
	urlMu.Lock()
	defer urlMu.Unlock()
	urlBuilder = f
}

// urlOf 实现 {url} 标签：按命名路由生成地址。
//
// 编译产物形如 {{url "post.read" "id" $id "tab" "info"}}，
// rest 是交替的 key/value。builder 未注入或参数不成对时返回空串——
// 模板是展示层，链接生成不出来宁可输出空，不要 500。
func urlOf(name string, rest ...any) string {
	urlMu.RLock()
	f := urlBuilder
	urlMu.RUnlock()
	if f == nil {
		return ""
	}

	var params map[string]any
	if len(rest) > 0 {
		if len(rest)%2 != 0 {
			return ""
		}
		params = make(map[string]any, len(rest)/2)
		for i := 0; i < len(rest); i += 2 {
			params[strOf(rest[i])] = rest[i+1]
		}
	}
	return f(name, params)
}

// sliceOf 实现 slice v start [end]，越界时自动截断到合法范围。
//
// 为什么要 clamp 而不是直接 panic：模板里的 offset/length 常来自配置或用户输入，
// 边界写错时应该输出少一些数据，而不是让整页 500。这与 Go 切片 panic 的取舍相反，
// 但模板是「展示层」，容错优先。
func sliceOf(v any, args ...int) any {
	rv := reflect.ValueOf(v)
	if !rv.IsValid() {
		return []any{}
	}
	switch rv.Kind() {
	case reflect.Slice, reflect.Array, reflect.String:
	default:
		return v
	}

	n := rv.Len()
	start, end := 0, n
	if len(args) > 0 {
		start = args[0]
	}
	if len(args) > 1 {
		end = args[1]
	}

	if start < 0 {
		start = 0
	}
	if start > n {
		start = n
	}
	if end < start {
		end = start
	}
	if end > n {
		end = n
	}

	if rv.Kind() == reflect.String {
		return rv.String()[start:end]
	}
	return rv.Slice(start, end).Interface()
}

// Get 按点路径从任意值里取值。
//
//	Get(data, "user.nickname")
//	Get(data, "list.0.name")
//
// 支持 map[string]any、结构体字段（大小写不敏感）、切片索引、方法调用。
// 任何一段取不到时返回 ""，与 ThinkPHP 的"缺失变量输出空"行为一致。
func Get(root any, path string) any {
	if path == "" {
		return root
	}

	cur := root
	for _, seg := range strings.Split(path, ".") {
		if seg == "" {
			continue
		}
		next, ok := step(cur, seg)
		if !ok {
			return ""
		}
		cur = next
	}
	return cur
}

func step(v any, key string) (any, bool) {
	if v == nil {
		return nil, false
	}

	// 先处理最常见的 map[string]any
	if m, ok := v.(map[string]any); ok {
		out, exists := m[key]
		return out, exists
	}
	if m, ok := v.(map[string]string); ok {
		out, exists := m[key]
		return out, exists
	}

	rv := reflect.ValueOf(v)

	// 先试方法：模板里常写 {$page.HTML}，HTML 是指针接收者，
	// 一旦解引用成 struct 值就取不到了，所以必须在解引用之前试。
	if out, ok := callNoArg(rv, key); ok {
		return out, true
	}

	for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return nil, false
		}
		rv = rv.Elem()
	}

	// 解引用后再试一次（值接收者的方法）
	if out, ok := callNoArg(rv, key); ok {
		return out, true
	}

	switch rv.Kind() {
	case reflect.Map:
		if rv.Type().Key().Kind() == reflect.String {
			out := rv.MapIndex(reflect.ValueOf(key).Convert(rv.Type().Key()))
			if out.IsValid() {
				return out.Interface(), true
			}
		}
		return nil, false

	case reflect.Slice, reflect.Array:
		idx, err := strconv.Atoi(key)
		if err != nil || idx < 0 || idx >= rv.Len() {
			return nil, false
		}
		return rv.Index(idx).Interface(), true

	case reflect.Struct:
		// 字段名大小写不敏感，兼容 {$user.Nickname} 与 {$user.nickname}
		rt := rv.Type()
		for i := range rt.NumField() {
			f := rt.Field(i)
			if !f.IsExported() {
				continue
			}
			if strings.EqualFold(f.Name, key) {
				return rv.Field(i).Interface(), true
			}
		}
		return nil, false
	}
	return nil, false
}

// defaultOf 实现 |default='x'：值为空时取默认值。
//
// 管道里是 {{ get . "a" | dflt "x" }}，所以签名是 (def, v)。
func defaultOf(def, v any) any {
	if v == nil {
		return def
	}
	if s, ok := v.(string); ok && s == "" {
		return def
	}
	return v
}

// strOf 把任意值转成字符串，比较标签与 eq 判断依赖它做宽松比较。
func strOf(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

// numOf 把任意值转成 float64，用于数值比较。
func numOf(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case int32:
		return float64(x)
	case string:
		var f float64
		if _, err := fmt.Sscanf(strings.TrimSpace(x), "%f", &f); err == nil {
			return f
		}
	}
	return 0
}

// seqOf 生成 {for} 的迭代序列，对应 PHP 的
//
//	for ($i = $start; $i < $end; $i += $step)
//
// cmp 为比较方式：lt（默认，不含末尾）/ elt（含末尾）/ gt / egt。
// 上限定在 10000 次，防止模板写错时（end 填了 100000000）把进程拖死。
func seqOf(start, end, step any, cmp ...string) []int64 {
	s, e, st := int64Of(start), int64Of(end), int64Of(step)
	if st == 0 {
		st = 1
	}

	mode := "lt"
	if len(cmp) > 0 && cmp[0] != "" {
		mode = strings.ToLower(cmp[0])
	}

	const maxIter = 10000
	out := make([]int64, 0, 16)

	push := func(v int64) bool {
		out = append(out, v)
		return len(out) < maxIter
	}

	switch {
	case st > 0:
		switch mode {
		case "elt": // <=
			for i := s; i <= e; i += st {
				if !push(i) {
					return out
				}
			}
		default: // <
			for i := s; i < e; i += st {
				if !push(i) {
					return out
				}
			}
		}
	case st < 0:
		switch mode {
		case "egt": // >=
			for i := s; i >= e; i += st {
				if !push(i) {
					return out
				}
			}
		default: // >
			for i := s; i > e; i += st {
				if !push(i) {
					return out
				}
			}
		}
	}
	return out
}

// int64Of 把模板里的值转成 int64（seq 的参数可能来自变量，类型不确定）。
func int64Of(v any) int64 {
	switch x := v.(type) {
	case int:
		return int64(x)
	case int8:
		return int64(x)
	case int16:
		return int64(x)
	case int32:
		return int64(x)
	case int64:
		return x
	case uint:
		return int64(x)
	case uint64:
		return int64(x)
	case float32:
		return int64(x)
	case float64:
		return int64(x)
	case string:
		var n int64
		if _, err := fmt.Sscan(strings.TrimSpace(x), &n); err == nil {
			return n
		}
	}
	return 0
}

// isEmptyOf 判断值是否为空（对应 TP 的 empty 标签）。
func isEmptyOf(v any) bool {
	if v == nil {
		return true
	}
	if s, ok := v.(string); ok {
		return s == ""
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
		return rv.Len() == 0
	}
	return false
}

func md5Of(v any) string {
	sum := md5.Sum([]byte(fmt.Sprint(v)))
	return hex.EncodeToString(sum[:])
}

func rawHTML(v any) template.HTML {
	return template.HTML(fmt.Sprint(v)) //nolint:gosec // 由模板作者显式选择不转义
}

func joinOf(sep string, v any) string {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return fmt.Sprint(v)
	}
	parts := make([]string, rv.Len())
	for i := range rv.Len() {
		parts[i] = fmt.Sprint(rv.Index(i).Interface())
	}
	return strings.Join(parts, sep)
}

func lenOf(v any) int {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map, reflect.String:
		return rv.Len()
	}
	return 0
}

// callNoArg 调用无参方法，返回第一个非 error 的返回值。
func callNoArg(rv reflect.Value, name string) (any, bool) {
	if !rv.IsValid() {
		return nil, false
	}
	m := rv.MethodByName(capitalize(name))
	if !m.IsValid() || m.Type().NumIn() != 0 || m.Type().NumOut() == 0 {
		return nil, false
	}

	out := m.Call(nil)
	for _, o := range out {
		if _, isErr := o.Interface().(error); isErr {
			continue
		}
		return o.Interface(), true
	}
	return nil, false
}

// capitalize 首字母大写（字符串已废弃 Title）。
func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// formatDate 用 PHP 的日期格式输出时间（对应 {:date('Y-m-d', $t)}）。
func formatDate(format string, v any) string {
	t, ok := toTime(v)
	if !ok {
		return ""
	}
	return t.Format(phpLayout(format))
}

func toTime(v any) (time.Time, bool) {
	switch x := v.(type) {
	case time.Time:
		return x, true
	case *time.Time:
		if x == nil {
			return time.Time{}, false
		}
		return *x, true
	case int64:
		return time.Unix(x, 0), true
	case int:
		return time.Unix(int64(x), 0), true
	case string:
		for _, layout := range []string{
			"2006-01-02 15:04:05", time.RFC3339, "2006-01-02",
		} {
			if t, err := time.ParseInLocation(layout, x, time.Local); err == nil {
				return t, true
			}
		}
	}
	return time.Time{}, false
}

// phpLayout 把 PHP 日期格式转成 Go 的 layout。
//
//	Y → 2006, m → 01, d → 02, H → 15, i → 04, s → 05
func phpLayout(format string) string {
	repl := []struct{ php, golang string }{
		{"Y", "2006"}, {"y", "06"},
		{"m", "01"}, {"n", "1"},
		{"d", "02"}, {"j", "2"},
		{"H", "15"}, {"G", "15"},
		{"i", "04"}, {"s", "05"},
		{"A", "PM"}, {"a", "pm"},
		{"T", "MST"},
	}

	var b strings.Builder
	for _, r := range format {
		s := string(r)
		replaced := false
		for _, m := range repl {
			if s == m.php {
				b.WriteString(m.golang)
				replaced = true
				break
			}
		}
		if !replaced {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ── 判断类标签的辅助函数 ─────────────────────────────────────────────
//
// 这几个函数服务于 {in} / {between} / {present} / {defined} 等标签。
// 共同原则：类型不匹配或取值失败时返回 false，不 panic——
// 模板是展示层，一个数据形状不对不该让整页 500。

// isInOf 实现 `v in list`：判断 v 是否在集合里。
//
// list 支持切片、数组、以及逗号分隔的字符串（`{in name="status" value="1,2,3"}`）。
// 比较按字符串形式进行，与 TP 的 in 标签一致——
// 模板里 value 常写成 `"1,2,3"`，而实际数据可能是 int，
// 按字符串比才符合直觉。
func isInOf(v any, list any, rest ...any) bool {
	items := toListOf(list)
	items = append(items, rest...)
	for _, item := range items {
		if strOf(v) == strOf(item) {
			return true
		}
	}
	return false
}

// isBetweenOf 实现 `a <= v <= b`（闭区间，与 TP 一致）。
//
// 非数值时返回 false：没法比较大小就说「不在区间里」，
// 比猜一个结果安全。
func isBetweenOf(v, low, high any) bool {
	x, ok1 := toFloatOK(v)
	lo, ok2 := toFloatOK(low)
	hi, ok3 := toFloatOK(high)
	if !ok1 || !ok2 || !ok3 {
		return false
	}
	// 区间端点写反时按「无解」处理，而不是自动交换——
	// 自动交换会把「配置写错了」掩盖成「能跑但结果怪」
	return x >= lo && x <= hi
}

// isPresentOf 实现 {present}：变量已定义且非空字符串。
//
// 与 empty 的区别是 TP 的定义：present 要求「有值且不是空串」，
// 对容器不展开判断。
func isPresentOf(v any) bool {
	if v == nil {
		return false
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.String:
		return rv.Len() > 0
	case reflect.Pointer, reflect.Interface:
		return !rv.IsNil()
	}
	return true
}

// isDefinedOf 实现 {defined}：变量有值（含 0、空串、空切片）。
//
// 与 present 的差别：defined 只问「有没有」，不问「空不空」。
// 模板里拿到 nil 就是没有——Go 没有 PHP 的 isset 那种
// 「未定义变量」概念，nil 是唯一的「缺失」表示。
func isDefinedOf(v any) bool {
	if v == nil {
		return false
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface:
		return !rv.IsNil()
	}
	return true
}

// strEqOf 实现 {heq}：严格相等（类型与值都相同）。
//
// heq 的 h 是「完全」的意思。TP 里 heq 用 === 比较，
// 而 eq 用 ==。在模板里这个差别主要体现在 1 与 "1"：
// eq 认为是同一个，heq 认为不是。
func strEqOf(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	av, bv := reflect.ValueOf(a), reflect.ValueOf(b)
	if av.Type() != bv.Type() {
		return false
	}
	return fmt.Sprint(a) == fmt.Sprint(b)
}

// toListOf 把各种「集合」形态统一成 []any。
//
// 支持：切片/数组、逗号分隔字符串、单个值。
// 逗号分隔是必需的——模板里 `value="1,2,3"` 是最常见的写法。
func toListOf(v any) []any {
	if v == nil {
		return nil
	}

	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		out := make([]any, 0, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			out = append(out, rv.Index(i).Interface())
		}
		return out
	case reflect.String:
		parts := strings.Split(rv.String(), ",")
		out := make([]any, 0, len(parts))
		for _, p := range parts {
			out = append(out, strings.TrimSpace(p))
		}
		return out
	}
	return []any{v}
}

// toFloatOK 尝试转成 float64，失败时 ok=false。
//
// 与 numOf 的分工：numOf 是「尽力转，转不了当 0」（模板输出用，
// 显示 0 好过显示报错）；toFloatOK 是「转不了就别比」
// （判断用，把不可比较当成 false，而不是误判成 0 落在区间内）。
func toFloatOK(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int8:
		return float64(x), true
	case int16:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint:
		return float64(x), true
	case uint8:
		return float64(x), true
	case uint16:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return 0, false
		}
		return f, true
	}
	return 0, false
}
