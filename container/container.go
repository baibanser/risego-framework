// Package container 是最小的服务注册表。
//
// 它替代 ThinkPHP 的动态容器，只做一件事：按名字取服务。
// 依赖在启动时显式装配，运行期只做查表——没有反射、没有隐式解析。
package container

import (
	"fmt"
	"sort"
	"sync"
)

// Factory 是延迟创建服务的工厂。
type Factory func(c *Container) any

// Container 是并发安全的服务表。
type Container struct {
	mu        sync.RWMutex
	factories map[string]Factory
	instances map[string]any
	resolving map[string]bool
}

// New 创建空容器。
func New() *Container {
	return &Container{
		factories: map[string]Factory{},
		instances: map[string]any{},
		resolving: map[string]bool{},
	}
}

// Bind 注册一个延迟创建的工厂（首次 Resolve 时执行一次，结果缓存）。
func (c *Container) Bind(name string, f Factory) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.factories[name] = f
	delete(c.instances, name)
}

// Set 直接绑定一个已创建的实例。
func (c *Container) Set(name string, v any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.instances[name] = v
	delete(c.factories, name)
}

// Has 判断服务是否可解析。
func (c *Container) Has(name string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if _, ok := c.instances[name]; ok {
		return true
	}
	_, ok := c.factories[name]
	return ok
}

// Resolve 取出服务，必要时执行工厂。不存在或循环依赖时返回 (nil, false)。
func (c *Container) Resolve(name string) (any, bool) {
	c.mu.RLock()
	if v, ok := c.instances[name]; ok {
		c.mu.RUnlock()
		return v, true
	}
	f, hasFactory := c.factories[name]
	c.mu.RUnlock()

	if !hasFactory {
		return nil, false
	}

	c.mu.Lock()
	if v, ok := c.instances[name]; ok {
		c.mu.Unlock()
		return v, true
	}
	if c.resolving[name] {
		c.mu.Unlock()
		// 循环依赖是装配期错误，静默返回 nil 只会把问题推迟到运行期
		panic(fmt.Sprintf("container: circular dependency detected while resolving %q", name))
	}
	c.resolving[name] = true
	c.mu.Unlock()

	// 工厂执行期间不持锁，避免工厂内部再 Resolve 造成死锁
	v := f(c)

	c.mu.Lock()
	delete(c.resolving, name)
	c.instances[name] = v
	c.mu.Unlock()

	return v, true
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
	out := make([]string, 0, len(c.instances)+len(c.factories))
	for k := range c.instances {
		out = append(out, k)
	}
	for k := range c.factories {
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
