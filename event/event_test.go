package event_test

import (
	"errors"
	"testing"

	"github.com/baibanser/risego-framework/event"
)

func TestListenAndFire(t *testing.T) {
	bus := event.New()

	var got []string
	bus.Listen("user.login", func(e *event.Event) error {
		got = append(got, "a")
		return nil
	})
	bus.Listen("user.login", func(e *event.Event) error {
		got = append(got, "b")
		return nil
	})

	if err := bus.Fire("user.login"); err != nil {
		t.Fatalf("Fire 失败: %v", err)
	}
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("执行顺序不符: %v", got)
	}
}

// 优先级数字大的先执行；同优先级按注册顺序（稳定）。
func TestPriority(t *testing.T) {
	bus := event.New()

	var got []string
	bus.Listen("x", func(e *event.Event) error { got = append(got, "low"); return nil }, event.Priority(-1))
	bus.Listen("x", func(e *event.Event) error { got = append(got, "high"); return nil }, event.Priority(100))
	bus.Listen("x", func(e *event.Event) error { got = append(got, "mid"); return nil })

	if err := bus.Fire("x"); err != nil {
		t.Fatal(err)
	}
	want := []string{"high", "mid", "low"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("优先级顺序不符: %v", got)
		}
	}
}

// 监听器返回 error 时中止，并把错误传给调用方。
func TestErrorStopsChain(t *testing.T) {
	bus := event.New()
	boom := errors.New("boom")

	var called bool
	bus.Listen("x", func(e *event.Event) error { return boom })
	bus.Listen("x", func(e *event.Event) error { called = true; return nil })

	err := bus.Fire("x")
	if !errors.Is(err, boom) {
		t.Fatalf("应返回监听器的错误: %v", err)
	}
	if called {
		t.Fatal("出错后不应继续执行后续监听器")
	}
}

// Cancel 的语义：已执行的不回滚，后续的不执行，但 Fire 返回 nil。
func TestCancel(t *testing.T) {
	bus := event.New()

	var got []string
	bus.Listen("x", func(e *event.Event) error {
		got = append(got, "first")
		e.Cancel()
		return nil
	})
	bus.Listen("x", func(e *event.Event) error {
		got = append(got, "second")
		return nil
	})

	if err := bus.Fire("x"); err != nil {
		t.Fatalf("Cancel 不应返回错误: %v", err)
	}
	if len(got) != 1 || got[0] != "first" {
		t.Fatalf("Cancel 后应停止: %v", got)
	}
}

func TestData(t *testing.T) {
	bus := event.New()

	var name string
	bus.Listen("x", func(e *event.Event) error {
		name = e.GetString("name")
		return nil
	})

	if err := bus.Fire("x", event.WithData("name", "张三"), event.WithData("age", 20)); err != nil {
		t.Fatal(err)
	}
	if name != "张三" {
		t.Fatalf("载荷读取失败: %q", name)
	}
}

// 一次性监听器只执行一次，之后自动移除。
func TestOnce(t *testing.T) {
	bus := event.New()

	count := 0
	bus.Listen("x", func(e *event.Event) error { count++; return nil }, event.Once())

	_ = bus.Fire("x")
	_ = bus.Fire("x")
	_ = bus.Fire("x")

	if count != 1 {
		t.Fatalf("Once 监听器应只执行 1 次，实际 %d", count)
	}
	if bus.Count("x") != 0 {
		t.Fatalf("Once 执行后应被移除，剩余 %d", bus.Count("x"))
	}
}

// 通配：user.* 能命中 user.login。
func TestWildcard(t *testing.T) {
	bus := event.New()

	var got []string
	bus.Listen("user.*", func(e *event.Event) error {
		got = append(got, "wild:"+e.Name)
		return nil
	})

	_ = bus.Fire("user.login")
	_ = bus.Fire("user.logout")
	_ = bus.Fire("order.paid") // 不该命中

	if len(got) != 2 {
		t.Fatalf("通配匹配次数不符: %v", got)
	}
}

func TestHasCountNamesRemove(t *testing.T) {
	bus := event.New()
	bus.Listen("a", func(e *event.Event) error { return nil })
	bus.Listen("b", func(e *event.Event) error { return nil })

	if !bus.Has("a") || bus.Has("c") {
		t.Fatal("Has 判断错误")
	}
	if bus.Count("a") != 1 {
		t.Fatalf("Count 错误: %d", bus.Count("a"))
	}
	if names := bus.Names(); len(names) != 2 {
		t.Fatalf("Names 错误: %v", names)
	}

	bus.Remove("a")
	if bus.Has("a") {
		t.Fatal("Remove 后应不存在")
	}
}

func TestFireEmptyName(t *testing.T) {
	bus := event.New()
	if err := bus.Fire(""); err == nil {
		t.Fatal("空事件名应报错")
	}
}

// ── T3 回归（审查 E1）────────────────────────────────────────────────

// E1 回归：注册在通配名上的 once 监听器触发后必须按注册名移除，
// 不能按触发名去精确桶里找（那里根本没有它）。
func TestWildcardOnceRemoved(t *testing.T) {
	b := event.New()
	calls := 0
	b.Listen("user.*", func(e *event.Event) error {
		calls++
		return nil
	}, event.Once())

	if err := b.Fire("user.login"); err != nil {
		t.Fatalf("Fire 失败: %v", err)
	}
	if err := b.Fire("user.login"); err != nil {
		t.Fatalf("第二次 Fire 失败: %v", err)
	}

	if calls != 1 {
		t.Fatalf("once 监听器应只执行一次，实际 %d", calls)
	}
	if n := b.Count("user.login"); n != 0 {
		t.Fatalf("触发后应从表中移除，残留 %d 条", n)
	}
	if b.Has("user.*") {
		t.Fatal("通配桶应已清空")
	}
}
