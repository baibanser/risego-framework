package session_test

import (
	"context"
	"testing"

	"github.com/baibanser/risego-framework/session"
)

func newSession(t *testing.T) *session.Session {
	t.Helper()
	m := session.NewManager(session.NewMemory())
	s, err := m.Load(context.Background(), "")
	if err != nil {
		t.Fatalf("创建会话失败: %v", err)
	}
	return s
}

// Flash 的核心契约：写一次，读一次，第二次读到空。
func TestFlashOneShot(t *testing.T) {
	s := newSession(t)

	s.Flash("success", "保存成功")

	if v := s.GetFlash("success"); v != "保存成功" {
		t.Fatalf("首次读取错误: %v", v)
	}
	// 第二次必须读不到——这是「一次性」的全部意义
	if v := s.GetFlash("success"); v != nil {
		t.Fatalf("第二次读取应为 nil，实际 %v", v)
	}
}

func TestFlashString(t *testing.T) {
	s := newSession(t)
	s.Flash("msg", "提示")

	if got := s.GetFlashString("msg"); got != "提示" {
		t.Fatalf("GetFlashString 错误: %q", got)
	}
	// 已消费
	if got := s.GetFlashString("msg"); got != "" {
		t.Fatalf("消费后应返回空串，实际 %q", got)
	}
}

func TestHasFlashDoesNotConsume(t *testing.T) {
	s := newSession(t)
	s.Flash("k", "v")

	if !s.HasFlash("k") {
		t.Fatal("HasFlash 应为 true")
	}
	// 检查不应消费
	if v := s.GetFlash("k"); v != "v" {
		t.Fatalf("HasFlash 误消费了值: %v", v)
	}
	if s.HasFlash("k") {
		t.Fatal("消费后 HasFlash 应为 false")
	}
}

func TestAllFlash(t *testing.T) {
	s := newSession(t)
	s.Flash("a", 1)
	s.Flash("b", 2)

	all := s.AllFlash()
	if len(all) != 2 || all["a"] != 1 || all["b"] != 2 {
		t.Fatalf("AllFlash 结果错误: %v", all)
	}

	// 取出后应清空
	if all := s.AllFlash(); len(all) != 0 {
		t.Fatalf("AllFlash 后应清空: %v", all)
	}
}

// 同名 Flash 覆盖：连续两次操作只应看到最后一次的提示。
func TestFlashOverwrite(t *testing.T) {
	s := newSession(t)
	s.Flash("msg", "第一次")
	s.Flash("msg", "第二次")

	if v := s.GetFlash("msg"); v != "第二次" {
		t.Fatalf("同名 Flash 应覆盖，实际 %v", v)
	}
}

// Flash 与普通数据不能互相污染。
func TestFlashNamespaceIsolation(t *testing.T) {
	s := newSession(t)

	s.Set("uid", 100)
	s.Flash("uid", "flash-uid")

	// 普通取值不受影响
	if v := s.Get("uid"); v != 100 {
		t.Fatalf("Flash 污染了普通数据: %v", v)
	}
	if v := s.GetFlash("uid"); v != "flash-uid" {
		t.Fatalf("Flash 取值错误: %v", v)
	}
	// 消费 Flash 后普通数据仍在
	if v := s.Get("uid"); v != 100 {
		t.Fatalf("消费 Flash 影响了普通数据: %v", v)
	}
}

func TestClearFlash(t *testing.T) {
	s := newSession(t)
	s.Flash("a", 1)
	s.ClearFlash()

	if s.HasFlash("a") {
		t.Fatal("ClearFlash 后应不存在")
	}
}

// Session 是请求级对象，按设计不支持跨 goroutine 并发写（与 TP 一致）。
// 这里验证的是「同一 goroutine 内反复读写不会出错」，而不是并发安全——
// 把请求状态共享到多个 goroutine 本身就是要避免的用法。
func TestFlashRepeatedAccess(t *testing.T) {
	s := newSession(t)
	for i := 0; i < 100; i++ {
		s.Flash("k", i)
		_ = s.GetFlash("k")
	}
	if s.HasFlash("k") {
		t.Fatal("反复读写后不应残留")
	}
}
