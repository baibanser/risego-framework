package cache_test

import (
	"context"
	"testing"
	"time"

	"github.com/baibanser/risego-framework/cache"
)

// 审查报告 P5.2 回归：Increment 必须保留原条目的 TTL。
// 此前自增一次 TTL 归零——带过期时间的限流计数器会变成永生键，
// 窗口永远不复位。
func TestMemoryIncrementPreservesTTL(t *testing.T) {
	m := cache.NewMemory()
	t.Cleanup(func() { _ = m.Close() })
	ctx := context.Background()

	if _, err := m.Increment(ctx, "rate", 1); err != nil {
		t.Fatal(err)
	}

	// 用短 TTL 覆盖，再自增，等过期后应读不到
	if err := m.Set(ctx, "rate", int64(5), 30*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	n, err := m.Increment(ctx, "rate", 1)
	if err != nil {
		t.Fatal(err)
	}
	if n != 6 {
		t.Fatalf("自增结果应为 6，实际 %d", n)
	}

	time.Sleep(50 * time.Millisecond)
	if _, ok, _ := m.Get(ctx, "rate"); ok {
		t.Fatal("Increment 后 TTL 应保留：过期后不应再读到")
	}
}
