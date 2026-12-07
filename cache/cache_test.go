package cache_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego-framework/cache"
)

// runStoreSuite 是所有驱动共用的契约测试。
func runStoreSuite(t *testing.T, s cache.Store) {
	t.Helper()
	ctx := context.Background()

	t.Run("SetGetString", func(t *testing.T) {
		if err := s.Set(ctx, "str", "hello", 0); err != nil {
			t.Fatal(err)
		}
		v, ok, err := s.Get(ctx, "str")
		if err != nil || !ok {
			t.Fatalf("读取失败: ok=%v err=%v", ok, err)
		}
		if v != "hello" {
			t.Fatalf("值不符: %#v", v)
		}
	})

	t.Run("TypesPreserved", func(t *testing.T) {
		cases := []any{int64(42), int(7), true, 3.5, []byte("raw")}
		for i, want := range cases {
			key := "t" + string(rune('a'+i))
			if err := s.Set(ctx, key, want, 0); err != nil {
				t.Fatal(err)
			}
			got, ok, err := s.Get(ctx, key)
			if err != nil || !ok {
				t.Fatalf("%s 读取失败: %v", key, err)
			}

			// int 与 int64 视为等价（跨驱动一致性）
			if n, isInt := got.(int64); isInt {
				if w, isW := want.(int); isW && n == int64(w) {
					continue
				}
			}
			if !equal(got, want) {
				t.Fatalf("%s 类型/值不符: want %#v got %#v", key, want, got)
			}
		}
	})

	t.Run("StructBecomesMap", func(t *testing.T) {
		type user struct {
			Name string `json:"name"`
			Age  int    `json:"age"`
		}
		if err := s.Set(ctx, "u", user{Name: "张三", Age: 18}, 0); err != nil {
			t.Fatal(err)
		}
		v, ok, _ := s.Get(ctx, "u")
		if !ok {
			t.Fatal("应命中")
		}
		m, ok := toMap(v)
		if !ok || m["name"] != "张三" {
			t.Fatalf("结构体应退化为 map: %#v", v)
		}
	})

	t.Run("TTLExpires", func(t *testing.T) {
		if err := s.Set(ctx, "tmp", "v", 40*time.Millisecond); err != nil {
			t.Fatal(err)
		}
		if _, ok, _ := s.Get(ctx, "tmp"); !ok {
			t.Fatal("刚写入应命中")
		}
		time.Sleep(80 * time.Millisecond)
		if _, ok, _ := s.Get(ctx, "tmp"); ok {
			t.Fatal("过期后不应命中")
		}
	})

	t.Run("HasDeleteClear", func(t *testing.T) {
		_ = s.Set(ctx, "a", 1, 0)
		_ = s.Set(ctx, "b", 2, 0)

		if ok, _ := s.Has(ctx, "a"); !ok {
			t.Fatal("Has 应为 true")
		}

		if err := s.Delete(ctx, "a"); err != nil {
			t.Fatal(err)
		}
		if ok, _ := s.Has(ctx, "a"); ok {
			t.Fatal("删除后 Has 应为 false")
		}

		if err := s.Clear(ctx); err != nil {
			t.Fatal(err)
		}
		if ok, _ := s.Has(ctx, "b"); ok {
			t.Fatal("Clear 后应全部失效")
		}
	})

	t.Run("Increment", func(t *testing.T) {
		_ = s.Delete(ctx, "cnt")

		n, err := s.Increment(ctx, "cnt", 1)
		if err != nil || n != 1 {
			t.Fatalf("首次自增: n=%d err=%v", n, err)
		}
		n, err = s.Increment(ctx, "cnt", 4)
		if err != nil || n != 5 {
			t.Fatalf("二次自增: n=%d err=%v", n, err)
		}

		v, ok, _ := s.Get(ctx, "cnt")
		if !ok {
			t.Fatal("自增后应可读")
		}
		if n, ok := v.(int64); !ok || n != 5 {
			t.Fatalf("计数器值不符: %#v", v)
		}
	})
}

func equal(a, b any) bool {
	switch x := a.(type) {
	case []byte:
		y, ok := b.([]byte)
		return ok && string(x) == string(y)
	}
	return a == b
}

func toMap(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok
}

func TestMemoryStore(t *testing.T) {
	runStoreSuite(t, cache.NewMemory())
}

func TestFileStore(t *testing.T) {
	s, err := cache.NewFile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runStoreSuite(t, s)
}

func TestRedisStore(t *testing.T) {
	r := cache.NewRedis(cache.RedisOptions{
		Addr:   "127.0.0.1:6379",
		Prefix: "risego:test:cache:",
	})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := r.Ping(ctx); err != nil {
		t.Skipf("跳过：redis 不可用 (%v)", err)
	}
	defer func() {
		_ = r.Clear(context.Background())
		_ = r.Close()
	}()

	runStoreSuite(t, r)
}

// Remember：未命中时执行回调并写入。
func TestRemember(t *testing.T) {
	s := cache.NewMemory()
	cache.SetDefault(s)

	ctx := context.Background()
	calls := 0
	fn := func() (any, error) {
		calls++
		return "computed", nil
	}

	v, err := cache.Remember(ctx, "rk", time.Minute, fn)
	if err != nil || v != "computed" {
		t.Fatalf("首次调用: v=%v err=%v", v, err)
	}
	if _, err := cache.Remember(ctx, "rk", time.Minute, fn); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("命中缓存后不应再执行回调，实际 %d 次", calls)
	}
}

// ── T4 回归（审查 CF-1/K-2/S-13 同源）────────────────────────────────

// CF-1 回归：File.Increment 保留原 TTL——带过期时间的计数器自增后
// 不得变成永生键（限流窗口必须照常复位，与 Memory.Increment 一致）。
func TestFileIncrementKeepsTTL(t *testing.T) {
	dir := t.TempDir()
	st, err := cache.NewFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := st.Set(ctx, "rl", int64(1), time.Minute); err != nil {
		t.Fatal(err)
	}

	if n, err := st.Increment(ctx, "rl", 1); err != nil || n != 2 {
		t.Fatalf("Increment = %d, %v（期望 2, nil）", n, err)
	}

	// 过期时间必须仍在未来（被保留），而不是重置为永不过期
	v, ok, err := st.Get(ctx, "rl")
	if err != nil || !ok {
		t.Fatalf("键应存在: %v %v", ok, err)
	}
	_ = v
	raw, err := os.ReadFile(filepath.Join(dir, entryFile(t, dir, "rl")))
	if err != nil {
		t.Fatal(err)
	}
	var e struct {
		Expire int64 `json:"e"`
	}
	if err := json.Unmarshal(raw, &e); err != nil {
		t.Fatal(err)
	}
	if e.Expire <= time.Now().UnixNano() {
		t.Fatalf("Increment 后 TTL 应被保留（仍在未来），实际 expire=%d", e.Expire)
	}
}

// entryFile 找到 key 对应的缓存文件名（哈希路径，测试里直接扫目录）。
func entryFile(t *testing.T, dir, key string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, en := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, en.Name()))
		if err != nil {
			continue
		}
		var e struct {
			Key string `json:"k"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Key == key {
			return en.Name()
		}
	}
	t.Fatalf("未找到键 %s 的缓存文件", key)
	return ""
}

// K-2 回归：uint8/uint16 编码分支补齐——往返必须保持整数类型，
// 不得走 JSON 退化为 float64。
func TestUint8Uint16Roundtrip(t *testing.T) {
	ctx := context.Background()
	for _, st := range []cache.Store{cache.NewMemory()} {
		var u8 uint8 = 42
		var u16 uint16 = 65535
		if err := st.Set(ctx, "u8", u8, time.Minute); err != nil {
			t.Fatal(err)
		}
		if err := st.Set(ctx, "u16", u16, time.Minute); err != nil {
			t.Fatal(err)
		}
		if v, _, _ := st.Get(ctx, "u8"); v != int64(42) {
			t.Fatalf("uint8 往返应为 int64(42)，实际 %v (%T)", v, v)
		}
		if v, _, _ := st.Get(ctx, "u16"); v != int64(65535) {
			t.Fatalf("uint16 往返应为 int64(65535)，实际 %v (%T)", v, v)
		}
	}
}

// S-13 同源回归：同一缓存键并发 Set 不得报错。
func TestFileConcurrentSetSameKey(t *testing.T) {
	st, err := cache.NewFile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			if err := st.Set(ctx, "hot", n, time.Minute); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("并发 Set 报错: %v", err)
	}
}
