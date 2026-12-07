package session_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego-framework/session"
)

// 审查报告 P6 回归：同一会话 ID 的并发请求此前共享存储 map 引用，
// -race 必抓。现在 Read/Write 都走副本，存储 map 不越过锁边界。
func TestMemoryConcurrentSameSession(t *testing.T) {
	store := session.NewMemory()
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				s, err := store.Read(ctx, "race-session")
				if err != nil {
					t.Errorf("Read: %v", err)
					return
				}
				if s == nil {
					s = map[string]any{}
				}
				s["g"] = n
				s["j"] = j
				if err := store.Write(ctx, "race-session", s, time.Minute); err != nil {
					t.Errorf("Write: %v", err)
					return
				}
			}
		}(i)
	}
	wg.Wait()
}

// Read 返回副本：改动返回值不影响存储，Write 存的也是副本。
func TestMemoryReadIsolatedCopy(t *testing.T) {
	store := session.NewMemory()
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()

	if err := store.Write(ctx, "iso", map[string]any{"k": 1}, time.Minute); err != nil {
		t.Fatal(err)
	}
	s, _ := store.Read(ctx, "iso")
	s["k"] = 999 // 改副本

	again, _ := store.Read(ctx, "iso")
	if again["k"] != 1 {
		t.Fatalf("Read 应返回副本，改动不应穿透：got %v", again["k"])
	}
}

// 过期条目在 Read 命中时被清除（不再只靠同 ID 再写入覆盖）。
func TestMemoryExpiredEntryRemovedOnRead(t *testing.T) {
	store := session.NewMemory()
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()

	if err := store.Write(ctx, "exp", map[string]any{"k": 1}, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	if s, _ := store.Read(ctx, "exp"); s != nil {
		t.Fatal("过期后应读不到")
	}
	// 内部条目应已被删除（通过再次写入前没有残留验证不了，直接看行为即可）
}
