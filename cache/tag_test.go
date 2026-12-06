package cache

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// TestTagSetAndClear 验证标签的基本闭环：登记 → Clear 一锅端。
func TestTagSetAndClear(t *testing.T) {
	ctx := context.Background()
	store := NewMemory()
	tc := Tag(store, "user_1")

	if err := tc.Set(ctx, "profile", "资料", time.Hour); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := tc.Set(ctx, "list:page1", []string{"a", "b"}, time.Hour); err != nil {
		t.Fatalf("Set: %v", err)
	}
	// 不挂标签的键
	if err := store.Set(ctx, "other", "无关数据", time.Hour); err != nil {
		t.Fatalf("Set other: %v", err)
	}

	if v, ok, _ := tc.Get(ctx, "profile"); !ok || v != "资料" {
		t.Fatalf("Get 应命中: %v %v", v, ok)
	}

	if err := tc.Clear(ctx); err != nil {
		t.Fatalf("Clear: %v", err)
	}

	for _, k := range []string{"profile", "list:page1"} {
		if ok, _ := store.Has(ctx, k); ok {
			t.Fatalf("Clear 后 %q 应被删除", k)
		}
	}
	if ok, _ := store.Has(ctx, "other"); !ok {
		t.Fatal("未挂标签的键不应被 Clear 波及")
	}
	// 索引本身也应被清掉，避免无限增长
	if ok, _ := store.Has(ctx, tagPrefix+"user_1"); ok {
		t.Fatal("Clear 后标签索引应被删除")
	}
}

// TestTagMulti 同一键挂多个标签：任一标签 Clear 都删掉它，另一个标签的键不受影响。
func TestTagMulti(t *testing.T) {
	ctx := context.Background()
	store := NewMemory()

	a := Tag(store, "tag_a")
	if err := a.Set(ctx, "shared", "v", time.Hour); err != nil {
		t.Fatalf("Set: %v", err)
	}
	// 同一键再挂 tag_b
	b := Tag(store, "tag_b")
	if err := b.Set(ctx, "shared", "v", time.Hour); err != nil {
		t.Fatalf("Set: %v", err)
	}
	// tag_b 独有的键
	if err := b.Set(ctx, "only_b", "v", time.Hour); err != nil {
		t.Fatalf("Set: %v", err)
	}

	if err := a.Clear(ctx); err != nil {
		t.Fatalf("Clear tag_a: %v", err)
	}
	if ok, _ := store.Has(ctx, "shared"); ok {
		t.Fatal("任一标签 Clear 都应删掉共享键")
	}
	if ok, _ := store.Has(ctx, "only_b"); !ok {
		t.Fatal("tag_b 独有的键不应被 tag_a 的 Clear 波及")
	}

	if err := b.Clear(ctx); err != nil {
		t.Fatalf("Clear tag_b: %v", err)
	}
	if ok, _ := store.Has(ctx, "only_b"); ok {
		t.Fatal("tag_b Clear 应删掉 only_b")
	}
}

// TestTagRemember 验证带标签的 Remember。
func TestTagRemember(t *testing.T) {
	ctx := context.Background()
	store := NewMemory()
	tc := Tag(store, "report")

	calls := 0
	gen := func() (any, error) {
		calls++
		return "报表数据", nil
	}

	v1, err := tc.Remember(ctx, "daily", time.Hour, gen)
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}
	v2, err := tc.Remember(ctx, "daily", time.Hour, gen)
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if calls != 1 {
		t.Fatalf("第二次应命中缓存，工厂执行了 %d 次", calls)
	}
	if v1 != "报表数据" || v2 != "报表数据" {
		t.Fatalf("值不一致: %v / %v", v1, v2)
	}

	// Clear 后重新生成
	if err := tc.Clear(ctx); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if _, err := tc.Remember(ctx, "daily", time.Hour, gen); err != nil {
		t.Fatalf("Remember after clear: %v", err)
	}
	if calls != 2 {
		t.Fatalf("Clear 后应重新生成，工厂执行了 %d 次", calls)
	}
}

// TestTagFileDriver 标签索引走 Store 接口，文件驱动必须同样可用。
func TestTagFileDriver(t *testing.T) {
	ctx := context.Background()
	store, err := NewFile(t.TempDir())
	if err != nil {
		t.Fatalf("NewFile: %v", err)
	}

	tc := Tag(store, "export")
	for i := 0; i < 3; i++ {
		key := fmt.Sprintf("export:%d", i)
		if err := tc.Set(ctx, key, i, time.Hour); err != nil {
			t.Fatalf("Set %s: %v", key, err)
		}
	}

	if err := tc.Clear(ctx); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	for i := 0; i < 3; i++ {
		if ok, _ := store.Has(ctx, fmt.Sprintf("export:%d", i)); ok {
			t.Fatalf("export:%d 应被清掉", i)
		}
	}
}

// TestTagRepeatedSet 同一键重复挂同一标签应幂等，索引不膨胀。
func TestTagRepeatedSet(t *testing.T) {
	ctx := context.Background()
	store := NewMemory()
	tc := Tag(store, "hot")

	for i := 0; i < 3; i++ {
		if err := tc.Set(ctx, "same_key", "v", time.Hour); err != nil {
			t.Fatalf("Set #%d: %v", i, err)
		}
	}

	keys := tc.indexKeys(ctx, "hot")
	if len(keys) != 1 {
		t.Fatalf("重复登记应幂等，索引里有 %d 项: %v", len(keys), keys)
	}
}

// TestTagExpiredKeys 键自然过期后索引里留下僵尸登记，Clear 必须无害。
func TestTagExpiredKeys(t *testing.T) {
	ctx := context.Background()
	store := NewMemory()
	tc := Tag(store, "short")

	if err := tc.Set(ctx, "gone", "v", 30*time.Millisecond); err != nil {
		t.Fatalf("Set: %v", err)
	}
	time.Sleep(60 * time.Millisecond) // 等键过期

	if err := tc.Clear(ctx); err != nil {
		t.Fatalf("Clear 含已过期键的索引: %v", err)
	}
}
