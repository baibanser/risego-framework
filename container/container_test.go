package container_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/baibanser/risego-framework/container"
)

type service struct{ name string }

func TestBindIsLazyAndSingleton(t *testing.T) {
	c := container.New()

	var calls int32
	c.Bind("svc", func(*container.Container) any {
		atomic.AddInt32(&calls, 1)
		return &service{name: "a"}
	})

	if atomic.LoadInt32(&calls) != 0 {
		t.Fatal("Bind 不应立即执行工厂")
	}

	v1, ok := container.Get[*service](c, "svc")
	if !ok || v1.name != "a" {
		t.Fatalf("解析失败: %+v %v", v1, ok)
	}

	v2, _ := container.Get[*service](c, "svc")
	if v1 != v2 {
		t.Fatal("应为同一个实例")
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("工厂应只执行一次，实际 %d 次", n)
	}
}

func TestSetOverridesFactory(t *testing.T) {
	c := container.New()
	c.Bind("svc", func(*container.Container) any { return &service{name: "from-factory"} })
	c.Set("svc", &service{name: "manual"})

	v, _ := container.Get[*service](c, "svc")
	if v.name != "manual" {
		t.Fatalf("Set 应覆盖工厂，实际 %q", v.name)
	}
}

func TestMissing(t *testing.T) {
	c := container.New()
	if _, ok := c.Resolve("nope"); ok {
		t.Fatal("未注册的服务应返回 false")
	}
	if _, ok := container.Get[*service](c, "nope"); ok {
		t.Fatal("类型化读取也应返回 false")
	}
	if c.Has("nope") {
		t.Fatal("Has 应为 false")
	}
}

// 工厂内部可以再取别的服务，且不应死锁。
func TestNestedResolve(t *testing.T) {
	c := container.New()
	c.Bind("a", func(c *container.Container) any { return "A" })
	c.Bind("b", func(c *container.Container) any {
		a, _ := container.Get[string](c, "a")
		return a + "B"
	})

	v, ok := container.Get[string](c, "b")
	if !ok || v != "AB" {
		t.Fatalf("嵌套解析失败: %q %v", v, ok)
	}
}

// 循环依赖必须显式报错（panic），而不是死锁或静默返回 nil。
// 循环依赖必须 panic 并给出完整链条，而不是永久阻塞。
//
// 注意工厂里用的是 ResolveWithChain：只有把链接续下去，
// 「A 的工厂里解析 B，B 的工厂里又解析 A」才看得见 A 已经在链上。
// 用裸 Resolve 等于从根开始一条新链，跨层环就检测不到了——
// 那种情况会退化成「B 等 A、A 等 B」的死锁，可见传链的必要性。
func TestCircularDependency(t *testing.T) {
	c := container.New()

	// 用 BindCtx 才能传递解析链：工厂拿到 ctx，链上已经有自己。
	c.BindCtx("x", func(ctx context.Context, c *container.Container) (any, error) {
		v, _ := c.ResolveWithChain(ctx, "y")
		return v, nil
	})
	c.BindCtx("y", func(ctx context.Context, c *container.Container) (any, error) {
		v, _ := c.ResolveWithChain(ctx, "x")
		return v, nil
	})

	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("循环依赖应 panic")
		}
		msg := fmt.Sprint(r)
		if !strings.Contains(msg, "circular dependency") {
			t.Fatalf("错误信息应说明循环依赖: %s", msg)
		}
		// 链条要能看出 x → y → x
		if !strings.Contains(msg, "x → y → x") && !strings.Contains(msg, "x → y") {
			t.Fatalf("应打印完整链条: %s", msg)
		}
	}()
	c.Resolve("x")
}

// 并发首次解析只能执行一次工厂。
func TestConcurrentResolve(t *testing.T) {
	c := container.New()

	var calls int32
	c.Bind("svc", func(*container.Container) any {
		atomic.AddInt32(&calls, 1)
		return &service{name: "once"}
	})

	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, ok := c.Resolve("svc"); !ok {
				t.Error("并发解析失败")
			}
		}()
	}
	wg.Wait()

	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("并发下工厂执行了 %d 次", n)
	}
}

func TestNames(t *testing.T) {
	c := container.New()
	c.Set("b", 1)
	c.Bind("a", func(*container.Container) any { return 2 })

	names := c.Names()
	if len(names) != 2 || names[0] != "a" || names[1] != "b" {
		t.Fatalf("Names 未排序: %v", names)
	}
}
