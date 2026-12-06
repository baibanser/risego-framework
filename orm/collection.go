package orm

import (
	"encoding/json"
	"sort"
)

// Collection 是模型数据集（对应 ThinkPHP 的 think\Collection）。
//
// 与普通切片的关系：Collection 内部就是一个 []*T，可以直接 range、
// 取 len、按下标访问——不强制用户换思维。额外方法只是「链式加工」的便利。
//
//	list, _ := orm.Of[User](conn).Where("status", 1).Get()
//	names := list.Pluck(func(u *User) string { return u.Name })
//	total := list.Sum(func(u *User) int64 { return u.Score })
//
// 与 TP 的差异：TP 的 Collection 靠动态属性（$item->name）取字段，Go 里
// 必须给访问函数。多一个参数，换来的是编译期检查与 IDE 补全。
type Collection[T any] []*T

// NewCollection 包装一个切片。
func NewCollection[T any](items []*T) Collection[T] { return Collection[T](items) }

// Len 返回元素个数。
func (c Collection[T]) Len() int { return len(c) }

// IsEmpty 判断是否为空。
func (c Collection[T]) IsEmpty() bool { return len(c) == 0 }

// First 返回第一个元素，空集时返回 nil。
func (c Collection[T]) First() *T {
	if len(c) == 0 {
		return nil
	}
	return c[0]
}

// Last 返回最后一个元素，空集时返回 nil。
func (c Collection[T]) Last() *T {
	if len(c) == 0 {
		return nil
	}
	return c[len(c)-1]
}

// Each 遍历，回调返回 false 时提前结束（对应 TP 的 each）。
func (c Collection[T]) Each(fn func(i int, item *T) bool) Collection[T] {
	for i, item := range c {
		if !fn(i, item) {
			break
		}
	}
	return c
}

// Map 转换每个元素，返回新的泛型集合（对应 TP 的 map）。
//
//	names := list.Map(func(u *User) string { return u.Name })
func Map[T, R any](c Collection[T], fn func(*T) R) []R {
	out := make([]R, 0, len(c))
	for _, item := range c {
		out = append(out, fn(item))
	}
	return out
}

// Filter 过滤（对应 TP 的 filter）。
func (c Collection[T]) Filter(fn func(*T) bool) Collection[T] {
	out := make(Collection[T], 0, len(c))
	for _, item := range c {
		if fn(item) {
			out = append(out, item)
		}
	}
	return out
}

// Reject 反向过滤：保留不满足条件的。
func (c Collection[T]) Reject(fn func(*T) bool) Collection[T] {
	return c.Filter(func(item *T) bool { return !fn(item) })
}

// Pluck 抽取一列，返回切片（对应 TP 的 column）。
//
//	emails := list.Pluck(func(u *User) string { return u.Email })
func Pluck[T, R any](c Collection[T], fn func(*T) R) []R {
	out := make([]R, 0, len(c))
	for _, item := range c {
		out = append(out, fn(item))
	}
	return out
}

// PluckMap 抽取两列组成映射：key → value（对应 TP 的 column('name', 'id')）。
//
//	byID := orm.PluckMap(list, func(u *User) int64 { return u.ID },
//	                     func(u *User) string { return u.Name })
func PluckMap[T any, K comparable, V any](c Collection[T], keyFn func(*T) K, valFn func(*T) V) map[K]V {
	out := make(map[K]V, len(c))
	for _, item := range c {
		out[keyFn(item)] = valFn(item)
	}
	return out
}

// Sum 求和（对应 TP 的 sum）。
func Sum[T any, N number](c Collection[T], fn func(*T) N) N {
	var total N
	for _, item := range c {
		total += fn(item)
	}
	return total
}

// GroupBy 按 key 分组（对应 TP 的 group）。
//
//	byStatus := orm.GroupBy(list, func(u *User) string { return u.Status })
//
// 与 Pluck / Map 一样是包级函数——Go 不支持泛型方法，
// 引入新的类型参数的方法只能写在类型外面。
func GroupBy[T any, K comparable](c Collection[T], fn func(*T) K) map[K]Collection[T] {
	out := make(map[K]Collection[T])
	for _, item := range c {
		k := fn(item)
		out[k] = append(out[k], item)
	}
	return out
}

// Sort 原地排序（对应 TP 的 order）。需要稳定排序时用 SortStable。
func (c Collection[T]) Sort(less func(a, b *T) bool) Collection[T] {
	sort.Slice(c, func(i, j int) bool { return less(c[i], c[j]) })
	return c
}

// SortStable 稳定排序。
func (c Collection[T]) SortStable(less func(a, b *T) bool) Collection[T] {
	sort.SliceStable(c, func(i, j int) bool { return less(c[i], c[j]) })
	return c
}

// Chunk 按大小切块（对应 TP 的 chunk）。
func (c Collection[T]) Chunk(size int) []Collection[T] {
	if size <= 0 {
		size = 1
	}
	var out []Collection[T]
	for i := 0; i < len(c); i += size {
		end := i + size
		if end > len(c) {
			end = len(c)
		}
		out = append(out, c[i:end])
	}
	return out
}

// ToSlice 返回底层切片（不拷贝。
func (c Collection[T]) ToSlice() []*T { return c }

// ToMap 把每条记录转成 map（调用各自的 ToMap）。
//
// 与 TP 的 toArray 对应：会应用 Hidden/Visible/Append 与获取器。
func (c Collection[T]) ToMap() []map[string]any {
	out := make([]map[string]any, 0, len(c))
	for _, item := range c {
		// 约束 T 拥有 ToMap 方法（见类型约束说明）
		if m, ok := any(item).(interface{ ToMap() map[string]any }); ok {
			out = append(out, m.ToMap())
			continue
		}
		// 没有 ToMap 方法的模型（不嵌入 Base）：退化为 JSON 往返
		if b, err := json.Marshal(item); err == nil {
			var m map[string]any
			if err := json.Unmarshal(b, &m); err == nil {
				out = append(out, m)
				continue
			}
		}
	}
	return out
}

// number 是可用于求和的数值类型集合。
type number interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 |
		~float32 | ~float64
}
