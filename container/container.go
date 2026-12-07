// Package container 是最小的服务注册表。
//
// 它替代 ThinkPHP 的动态容器，只做一件事：按名字取服务。
// 依赖在启动时显式装配，运行期只做查表——没有反射、没有隐式解析。
package container

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Factory 是延迟创建服务的工厂。
//
// 工厂内部需要别的依赖时用 c.Resolve 即可。循环依赖检测靠
// context 里的解析链（见 ResolveWithChain）——工厂能拿到调用方的链，
// 才能真正发现 A→B→A。
type Factory func(c *Container) any

// FactoryCtx 是带解析 context 的工厂。需要检测跨层循环依赖时用它：
//
//	container.BindTx(c, "repo", func(ctx context.Context) (any, error) {
//	    db, err := container.Resolve[*DB](ctx, c, "db")
//	    ...
//	})
//
// ctx 里带着「已经解析过哪些服务」，所以 A→B→A 会在第二次进入 A
// 时立刻 panic，而不是死锁。
type FactoryCtx func(ctx context.Context, c *Container) (any, error)

// ChainKey 是解析链在 context 里的键。
type ChainKey struct{}

// Chain 返回 ctx 里的解析链（调试用）。
func Chain(ctx context.Context) []string {
	if ctx == nil {
		return nil
	}
	v, _ := ctx.Value(ChainKey{}).([]string)
	return append([]string(nil), v...)
}

// withChain 把 name 压入解析链。
func withChain(ctx context.Context, name string) context.Context {
	prev := Chain(ctx)
	next := make([]string, len(prev)+1)
	copy(next, prev)
	next[len(prev)] = name
	return context.WithValue(ctx, ChainKey{}, next)
}

// slot 是一个服务的注册状态。
//
// 把「工厂」与「正在解析」放在一起，是为了让单飞（singleflight）
// 的认领与放行在同一次加锁里完成，不留竞态窗口。
type slot struct {
	factory    Factory
	factoryCtx FactoryCtx
	mu         sync.Mutex
	// ready 非 nil 表示已有 goroutine 正在执行工厂，其余人等它关闭。
	ready chan struct{}
}

// Container 是并发安全的服务表。
type Container struct {
	mu        sync.RWMutex
	slots     map[string]*slot
	instances map[string]any
}

// New 创建空容器。
func New() *Container {
	return &Container{
		slots:     map[string]*slot{},
		instances: map[string]any{},
	}
}

// Bind 注册一个延迟创建的工厂（首次 Resolve 时执行一次，结果缓存）。
func (c *Container) Bind(name string, f Factory) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.slots[name] = &slot{factory: f}
	delete(c.instances, name)
}

// BindCtx 注册一个能拿到解析链的工厂。
//
// 与 Bind 的区别：工厂签名多了 ctx，用来在内部继续解析依赖并参与
// 循环检测。新代码优先用这个。
func (c *Container) BindCtx(name string, f FactoryCtx) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.slots[name] = &slot{factoryCtx: f}
	delete(c.instances, name)
}

// Set 直接绑定一个已创建的实例。
func (c *Container) Set(name string, v any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.instances[name] = v
	delete(c.slots, name)
}

// Has 判断服务是否可解析。
func (c *Container) Has(name string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if _, ok := c.instances[name]; ok {
		return true
	}
	_, ok := c.slots[name]
	return ok
}

// Resolve 取出服务，必要时执行工厂。不存在时返回 (nil, false)。
//
// 并发语义：同一服务的工厂全局只执行一次。多个 goroutine 同时首次
// 解析时，只有一个真正执行工厂，其余等它完成后共享同一实例。
//
// 循环依赖检测：早期实现用全局 resolving map，把「别人正在解析」
// 误判成「自己在递归」，导致并发首次解析直接 panic。现在改用
// context 传解析链——链天然按调用栈隔离，两种情形不会混淆。
//
// 运行期重绑定（审查 T3-CT1 登记，不改）：解析进行中 Bind/Set 同名
// 服务时，进行中的解析者持有旧 slot，完成后会把旧工厂的实例写进
// 缓存，压过新绑定。容器定位是启动期装配，重绑定不是支持的操作——
// 需要换实现时新建容器再整体切换。
func (c *Container) Resolve(name string) (any, bool) {
	return c.ResolveContext(context.Background(), name)
}

// ResolveContext 是带解析链的 Resolve。
//
// 工厂内部取依赖时用它，才能让链接续下去：
//
//	container.Bind(c, "repo", func(c *container.Container) any {
//	    return NewRepo(c.ResolveWithChain(ctx, "db"))  // 链上是 [repo]
//	})
func (c *Container) ResolveContext(ctx context.Context, name string) (any, bool) {
	for _, seen := range Chain(ctx) {
		if seen == name {
			panic(fmt.Sprintf("container: circular dependency detected: %s → %s",
				strings.Join(Chain(ctx), " → "), name))
		}
	}

	for {
		c.mu.RLock()
		if v, ok := c.instances[name]; ok {
			c.mu.RUnlock()
			return v, true
		}
		s, hasFactory := c.slots[name]
		c.mu.RUnlock()

		if !hasFactory {
			return nil, false
		}

		// s.mu 把「有人在解析吗」与「认领」放进同一临界区，不留竞态窗口。
		s.mu.Lock()
		if s.ready != nil {
			// 别人正在解析：等它完成，然后回到循环顶部重查 instances。
			done := s.ready
			s.mu.Unlock()
			<-done
			continue
		}

		// ready == nil 有两种可能：还没人认领，或上一个完成者刚把
		// ready 清空。后者 instances 已写好——必须先重查一次，否则会把
		// 「刚完成」误判成「没人做过」而再执行一次工厂。这正是并发下
		// 工厂跑两次的根因（窗口只有几条指令，快机器上难复现）。
		c.mu.RLock()
		cached, cachedOk := c.instances[name]
		c.mu.RUnlock()
		if cachedOk {
			s.mu.Unlock()
			return cached, true
		}

		// 真正的首次解析：认领，其余等待者将等本 goroutine 放行。
		// 循环依赖已在函数开头拦掉，所以这里的等待一定有结果。
		done := make(chan struct{})
		s.ready = done
		s.mu.Unlock()

		// 工厂执行、结果缓存、放行等待者三件事的顺序很关键：
		// 必须「先把实例写进 instances，再 close(done)」。反过来的话，
		// 等待者被唤醒后重查 instances 读到空，会自己认领再执行一次工厂。
		//
		// 用一次性 cleanup 保证 panic 路径也能放行等待者，否则它们永久阻塞。
		var releaseOnce sync.Once
		release := func() {
			releaseOnce.Do(func() {
				s.mu.Lock()
				s.ready = nil
				s.mu.Unlock()
				close(done)
			})
		}
		defer release()

		subCtx := withChain(ctx, name)

		var v any
		if s.factoryCtx != nil {
			out, err := s.factoryCtx(subCtx, c)
			if err != nil {
				panic(fmt.Sprintf("container: factory for %q failed: %v", name, err))
			}
			v = out
		} else {
			v = s.factory(c)
		}

		if v != nil {
			c.mu.Lock()
			c.instances[name] = v
			c.mu.Unlock()
		}

		// 先写缓存，再放行
		release()

		if v == nil {
			return nil, false
		}
		return v, true
	}
}

// ResolveWithChain 在给定 ctx 的链上继续解析 name。
//
// 语义：先把当前服务压入链，再解析子依赖。调用它的地方是「父工厂」，
// 也就是说 ctx 里已经记录了父链；本方法只负责把 name 加到链尾，
// 让 name 的工厂能看到完整路径。
//
// 具体做法在工厂执行前完成（见 ResolveContext 内部），
// 这里只是把 ctx 往下传的入口。
func (c *Container) ResolveWithChain(ctx context.Context, name string) (any, bool) {
	return c.ResolveContext(ctx, name)
}

// MustResolve 取出服务，不存在时 panic（仅用于启动期装配）。
func (c *Container) MustResolve(name string) any {
	v, ok := c.Resolve(name)
	if !ok {
		panic(fmt.Sprintf("container: service %q not registered", name))
	}
	return v
}

// Names 返回已注册的服务名（用于调试输出）。
func (c *Container) Names() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]string, 0, len(c.instances)+len(c.slots))
	for k := range c.instances {
		out = append(out, k)
	}
	for k := range c.slots {
		if _, ok := c.instances[k]; !ok {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// Get 是类型安全的取服务方式。
//
//	db, ok := container.Get[*db.Manager](app.Container(), "db")
func Get[T any](c *Container, name string) (T, bool) {
	v, ok := c.Resolve(name)
	if !ok {
		var zero T
		return zero, false
	}
	t, ok := v.(T)
	return t, ok
}

// Must 是 Get 的 panic 版本，仅用于启动期装配。
func Must[T any](c *Container, name string) T {
	v := c.MustResolve(name)
	t, ok := v.(T)
	if !ok {
		panic(fmt.Sprintf("container: service %q has unexpected type %T", name, v))
	}
	return t
}
