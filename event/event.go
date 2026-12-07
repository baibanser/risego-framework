// Package event 是事件总线（对应 ThinkPHP 的 Hook / 行为）。
//
// 与 ThinkPHP 的差异：TP 用 tags.php 配置「标签位 → 行为类」，
// 这里改成代码注册——编译期可查、可跳转、可重构：
//
//	bus.Listen("app_init", func(e *event.Event) error { ... })
//	bus.Fire("app_init", event.WithData("start", time.Now()))
//
// 保留的语义：同步执行（与 TP 一致），错误短路。
// 异步是另一件事（需要队列），不应该混在事件总线里，
// 否则「Fire 之后到底有没有执行」变成不可知。
package event

import (
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
)

// Event 是一次事件触发携带的数据。
type Event struct {
	// Name 是事件名。
	Name string
	// Data 是事件载荷，由监听器自由读取。
	Data map[string]any
	// 已取消：监听器可以中止后续监听器执行。
	canceled bool
}

// Get 读一个载荷字段。
func (e *Event) Get(key string) (any, bool) {
	v, ok := e.Data[key]
	return v, ok
}

// GetString 读字符串载荷。
func (e *Event) GetString(key string) string {
	if v, ok := e.Data[key]; ok {
		return fmt.Sprint(v)
	}
	return ""
}

// Cancel 中止后续监听器（已执行的不回滚）。
func (e *Event) Cancel() { e.canceled = true }

// Canceled 返回是否已被取消。
func (e *Event) Canceled() bool { return e.canceled }

// Option 是 Fire 的可选参数。
type Option func(*Event)

// WithData 附加载荷，可多次调用。
func WithData(key string, value any) Option {
	return func(e *Event) {
		if e.Data == nil {
			e.Data = map[string]any{}
		}
		e.Data[key] = value
	}
}

// Listener 是监听器。返回 error 时中止后续监听器并把错误传给 Fire 的调用方。
type Listener func(*Event) error

// listener 是带优先级的注册项。
type listener struct {
	fn       Listener
	priority int
	once     bool
	done     atomic.Bool
	order    int // 注册顺序，用于同优先级稳定排序
	// regName 是注册时的事件名。once 触发后按它移除——
	// Fire("user.login") 命中注册在 "user.*" 的监听器时，
	// 若按触发名查找会去翻 "user.login" 桶（不存在），监听器
	// 永远留在表里（审查 T3-E1）。
	regName string
}

// Bus 是事件总线。并发安全。
type Bus struct {
	mu    sync.RWMutex
	table map[string][]*listener
	seq   int64
}

// New 创建空总线。
func New() *Bus {
	return &Bus{table: map[string][]*listener{}}
}

// Listen 注册监听器。
//
//	bus.Listen("app_begin", fn)                 // 默认优先级 0
//	bus.Listen("app_begin", fn, event.Priority(10))  // 数字大的先执行
//
// 事件名支持末尾通配 `user.*`。
func (b *Bus) Listen(name string, fn Listener, opts ...ListenOption) *Bus {
	if fn == nil {
		return b
	}
	l := &listener{fn: fn, regName: name}
	for _, o := range opts {
		o(l)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	l.order = int(b.seq)
	b.table[name] = append(b.table[name], l)
	// 每次注册后排序：监听器数量很少（通常个位数），
	// 排序放在注册时而不是触发时，避免每次 Fire 都排一遍。
	sort.SliceStable(b.table[name], func(i, j int) bool {
		a, c := b.table[name][i], b.table[name][j]
		if a.priority != c.priority {
			return a.priority > c.priority
		}
		return a.order < c.order
	})
	return b
}

// ListenOption 配置单个监听器。
type ListenOption func(*listener)

// Priority 设置优先级，数字大的先执行（默认 0）。
func Priority(p int) ListenOption {
	return func(l *listener) { l.priority = p }
}

// Once 注册一次性监听器：触发一次后自动移除。
func Once() ListenOption {
	return func(l *listener) { l.once = true }
}

// Fire 触发事件，按优先级依次执行监听器。
//
// 任一监听器返回 error 时立即停止并返回该 error——
// 「登录成功后发邮件失败」不该阻止后续记账。
// 需要忽略错误时，监听器自己吞掉即可。
func (b *Bus) Fire(name string, opts ...Option) error {
	e := &Event{Name: name}
	for _, o := range opts {
		o(e)
	}
	return b.FireEvent(e)
}

// FireEvent 触发一个已经构造好的事件（便于测试与链式传递）。
func (b *Bus) FireEvent(e *Event) error {
	if e == nil {
		return fmt.Errorf("event: nil event")
	}
	if e.Name == "" {
		return fmt.Errorf("event: empty event name")
	}

	for _, l := range b.listenersFor(e.Name) {
		if e.canceled {
			return nil
		}
		if l.done.Load() {
			continue
		}
		if l.once {
			// 先标记再执行：并发的两次 Fire 只有一个能执行该监听器
			if !l.done.CompareAndSwap(false, true) {
				continue
			}
			b.remove(l.regName, l)
		}
		if err := l.fn(e); err != nil {
			return err
		}
	}
	return nil
}

// listenersFor 收集精确名与通配（`user.*`）的监听器。
func (b *Bus) listenersFor(name string) []*listener {
	b.mu.RLock()
	defer b.mu.RUnlock()

	out := append([]*listener(nil), b.table[name]...)

	// 通配匹配：`user.login` 命中 `user.*`
	for i := len(name) - 1; i >= 0; i-- {
		if name[i] == '.' {
			wildcard := name[:i] + ".*"
			if ls, ok := b.table[wildcard]; ok {
				out = append(out, ls...)
			}
			break
		}
	}
	return out
}

func (b *Bus) remove(name string, target *listener) {
	b.mu.Lock()
	defer b.mu.Unlock()
	ls := b.table[name]
	for i, l := range ls {
		if l == target {
			b.table[name] = append(ls[:i], ls[i+1:]...)
			return
		}
	}
}

// Has 判断某事件是否有监听器（含通配）。
func (b *Bus) Has(name string) bool {
	return len(b.listenersFor(name)) > 0
}

// Len 返回已注册的事件种类数（零分配）。
// 热路径的「有没有任何监听器」检查用它，不要走 Names()——
// 那会分配切片并排序，注册过任意监听器后每个请求都要付一次。
func (b *Bus) Len() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.table)
}

// Count 返回某事件的监听器数量。
func (b *Bus) Count(name string) int {
	return len(b.listenersFor(name))
}

// Names 返回所有已注册的事件名（排序后）。
func (b *Bus) Names() []string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]string, 0, len(b.table))
	for n := range b.table {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Remove 移除某事件的全部监听器。
func (b *Bus) Remove(name string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.table, name)
}

// ── 生命周期事件名（与 ThinkPHP 的标签位一致）──────────────────────────

const (
	// AppInit 应用初始化完成（配置、容器就绪）。
	AppInit = "app_init"
	// AppBegin 请求开始（路由已匹配）。
	AppBegin = "app_begin"
	// AppEnd 请求结束（响应已写出）。
	AppEnd = "app_end"
	// ActionBegin 控制器方法开始执行。
	ActionBegin = "action_begin"
	// ActionEnd 控制器方法执行完毕。
	ActionEnd = "action_end"
)
