package session_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego-framework/session"
)

// runSuite 是所有会话驱动共用的契约测试。
func runSuite(t *testing.T, store session.Store) {
	t.Helper()
	ctx := context.Background()

	m := session.NewManager(store, func(o *session.Options) {
		o.Cookie = "TEST_SID"
		o.TTL = time.Hour
	})

	t.Run("NewAndCommit", func(t *testing.T) {
		s, err := m.Load(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		if s.ID() == "" {
			t.Fatal("新会话应有 ID")
		}

		s.Set("uid", 1)
		s.Set("name", "张三")

		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		if err := s.Commit(ctx, w, r); err != nil {
			t.Fatal(err)
		}

		// 应下发 Cookie
		cookies := w.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Name != "TEST_SID" {
			t.Fatalf("未下发会话 Cookie: %#v", cookies)
		}
		if cookies[0].Value != s.ID() {
			t.Fatalf("Cookie 值与会话 ID 不一致")
		}
		if !cookies[0].HttpOnly {
			t.Fatal("会话 Cookie 必须是 HttpOnly")
		}

		// 重新加载
		s2, err := m.Load(ctx, cookies[0].Value)
		if err != nil {
			t.Fatal(err)
		}
		if s2.ID() != s.ID() {
			t.Fatalf("会话 ID 不一致: %s vs %s", s2.ID(), s.ID())
		}
		if got := toInt(s2.Get("uid")); got != 1 {
			t.Fatalf("uid 不符: %#v", s2.Get("uid"))
		}
		if s2.Get("name") != "张三" {
			t.Fatalf("name 不符: %#v", s2.Get("name"))
		}
	})

	t.Run("Destroy", func(t *testing.T) {
		s, _ := m.Load(ctx, "")
		s.Set("x", 1)

		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		_ = s.Commit(ctx, w, r)

		id := s.ID()
		s.Destroy()

		w2 := httptest.NewRecorder()
		if err := s.Commit(ctx, w2, r); err != nil {
			t.Fatal(err)
		}

		// Cookie 应被置空（MaxAge < 0）
		cookies := w2.Result().Cookies()
		if len(cookies) != 1 || cookies[0].MaxAge >= 0 {
			t.Fatalf("销毁后 Cookie 未失效: %#v", cookies)
		}

		// 服务端数据应被删除
		again, _ := m.Load(ctx, id)
		if again.ID() == id {
			t.Fatal("销毁后不应再加载到原会话")
		}
	})

	t.Run("InvalidIDStartsFresh", func(t *testing.T) {
		s, err := m.Load(ctx, "not-a-valid-id")
		if err != nil {
			t.Fatal(err)
		}
		if s.ID() == "not-a-valid-id" {
			t.Fatal("非法 ID 应被视为新会话")
		}
	})

	t.Run("DeleteKey", func(t *testing.T) {
		s, _ := m.Load(ctx, "")
		s.Set("a", 1)
		s.Delete("a")

		w := httptest.NewRecorder()
		_ = s.Commit(ctx, w, httptest.NewRequest(http.MethodGet, "/", nil))

		s2, _ := m.Load(ctx, s.ID())
		if s2.Get("a") != nil {
			t.Fatalf("删除后不应有值: %#v", s2.Get("a"))
		}
	})
}

func toInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	}
	return -1
}

func TestMemoryStore(t *testing.T) {
	runSuite(t, session.NewMemory())
}

func TestFileStore(t *testing.T) {
	store, err := session.NewFile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runSuite(t, store)
}

func TestRedisStore(t *testing.T) {
	store := session.NewRedis(session.RedisOptions{
		Addr:   "127.0.0.1:6379",
		Prefix: "risego:test:session:",
	})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := store.Ping(ctx); err != nil {
		t.Skipf("跳过：redis 不可用 (%v)", err)
	}
	defer store.Close()

	runSuite(t, store)
}

// 数字应保持整型，而不是退化成 float64。
func TestNumbersKeepIntegerType(t *testing.T) {
	ctx := context.Background()
	store, err := session.NewFile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := session.NewManager(store)

	s, _ := m.Load(ctx, "")
	s.Set("uid", 42)
	s.Set("ratio", 1.5)

	w := httptest.NewRecorder()
	if err := s.Commit(ctx, w, httptest.NewRequest(http.MethodGet, "/", nil)); err != nil {
		t.Fatal(err)
	}

	s2, _ := m.Load(ctx, s.ID())
	if _, ok := s2.Get("uid").(int64); !ok {
		t.Fatalf("uid 应为 int64，实际 %T", s2.Get("uid"))
	}
	if _, ok := s2.Get("ratio").(float64); !ok {
		t.Fatalf("ratio 应为 float64，实际 %T", s2.Get("ratio"))
	}
}

// Regenerate 应保留数据、换新 ID，并在 Commit 时销毁旧记录。
func TestRegenerateRotatesID(t *testing.T) {
	ctx := context.Background()
	store := session.NewMemory()
	m := session.NewManager(store)

	s, _ := m.Load(ctx, "")
	s.Set("uid", 1)
	if err := s.Commit(ctx, httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil)); err != nil {
		t.Fatal(err)
	}
	oldID := s.ID()

	// 模拟下一次请求：带旧 Cookie 加载，登录成功后轮换
	s2, _ := m.Load(ctx, oldID)
	if s2.ID() != oldID {
		t.Fatal("应按旧 ID 加载出同一会话")
	}
	s2.Regenerate()
	if s2.ID() == oldID {
		t.Fatal("轮换后应产生新 ID")
	}
	if _, ok := s2.Get("uid").(int64); ok {
		t.Fatalf("memory 驱动不经过 JSON，类型应原样保留 int，实际 %T", s2.Get("uid"))
	}

	w := httptest.NewRecorder()
	if err := s2.Commit(ctx, w, httptest.NewRequest(http.MethodGet, "/", nil)); err != nil {
		t.Fatal(err)
	}

	// 旧 ID 必须已失效
	got, err := store.Read(ctx, oldID)
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Fatal("旧会话记录应在 Commit 时销毁")
	}
	// 新 ID 可加载，且 Cookie 值为新 ID
	if _, err := m.Load(ctx, s2.ID()); err != nil {
		t.Fatal(err)
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Value != s2.ID() {
		t.Fatalf("应下发新 ID 的 Cookie: %#v", cookies)
	}
}

// 内存会话存储应在达到上限时驱逐，而不是无限增长。
func TestMemoryMaxEntriesEviction(t *testing.T) {
	ctx := context.Background()
	store := session.NewMemory()
	store.SetMaxEntries(5)

	m := session.NewManager(store, func(o *session.Options) { o.TTL = time.Minute })
	for i := 0; i < 20; i++ {
		s, _ := m.Load(ctx, "")
		s.Set("i", i)
		if err := s.Commit(ctx, httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil)); err != nil {
			t.Fatal(err)
		}
	}

	// 条目数不得突破上限
	if n := store.LenForTest(); n > 5 {
		t.Fatalf("条目数应 ≤ 5，实际 %d", n)
	}
}

// ── T4 回归（审查 S-13）──────────────────────────────────────────────

// S-13 回归：同一会话 ID 并发 Write 不得报错——唯一临时文件使
// rename 的原子性不依赖共享路径（前端并发 AJAX 是常态）。
func TestSessionFileConcurrentWrite(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过")
	}
	st, err := session.NewFile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	id := "0123456789abcdef0123456789abcdef"

	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			if err := st.Write(ctx, id, map[string]any{"n": n}, time.Minute); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("并发 Write 报错: %v", err)
	}
}
