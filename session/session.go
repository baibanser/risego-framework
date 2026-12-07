// Package session 提供服务端会话（对应 ThinkPHP 的 Session）。
//
//	s := c.Session()
//	s.Set("uid", 1)
//	uid := s.Get("uid")
//
// 会话 ID 随机生成并写入 Cookie，真正的数据存在服务端（memory / file / redis），
// 客户端拿不到也改不了内容。
package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"maps"
	"net/http"
	"sync"
	"time"
)

// Store 是会话存储驱动。
type Store interface {
	Read(ctx context.Context, id string) (map[string]any, error)
	Write(ctx context.Context, id string, data map[string]any, ttl time.Duration) error
	Destroy(ctx context.Context, id string) error
	Close() error
}

// 默认参数。
const (
	DefaultCookie = "RISE_SESSION" // 会话 Cookie 名，可被 session.cookie 覆盖
	DefaultTTL    = 2 * time.Hour  // 会话有效期，可被 session.ttl 覆盖
	idLength      = 32             // hex 字符数
)

// Options 是会话管理器的配置。
type Options struct {
	Cookie   string
	TTL      time.Duration
	Path     string
	Domain   string
	Secure   bool
	SameSite http.SameSite
}

// Manager 负责加载与落盘会话。
type Manager struct {
	store Store
	opt   Options
}

// NewManager 创建会话管理器。
func NewManager(store Store, opts ...func(*Options)) *Manager {
	o := Options{
		Cookie:   DefaultCookie,
		TTL:      DefaultTTL,
		Path:     "/",
		SameSite: http.SameSiteLaxMode,
	}
	for _, fn := range opts {
		fn(&o)
	}
	return &Manager{store: store, opt: o}
}

// Close 关闭底层存储。
func (m *Manager) Close() error { return m.store.Close() }

// CookieName 返回会话 Cookie 名。
func (m *Manager) CookieName() string { return m.opt.Cookie }

// TTL 返回会话有效期。
func (m *Manager) TTL() time.Duration { return m.opt.TTL }

// Load 按会话 ID 加载；ID 为空或不合法时返回新会话。
func (m *Manager) Load(ctx context.Context, id string) (*Session, error) {
	if !validID(id) {
		return m.New(), nil
	}

	data, err := m.store.Read(ctx, id)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return m.New(), nil
	}
	return &Session{m: m, id: id, data: data}, nil
}

// New 创建一个未落盘的新会话。
func (m *Manager) New() *Session {
	return &Session{
		m:     m,
		id:    newID(),
		data:  map[string]any{},
		dirty: true,
		isNew: true,
	}
}

// Session 是一次会话。
type Session struct {
	m     *Manager
	id    string
	data  map[string]any
	dirty bool
	isNew bool
	gone  bool // 已销毁
}

// ID 返回会话 ID。
func (s *Session) ID() string { return s.id }

// Get 读取值。
func (s *Session) Get(key string) any { return s.data[key] }

// Set 写入值。
func (s *Session) Set(key string, v any) {
	if s.data == nil {
		s.data = map[string]any{}
	}
	s.data[key] = v
	s.dirty = true
}

// Delete 删除键。
func (s *Session) Delete(key string) {
	delete(s.data, key)
	s.dirty = true
}

// Clear 清空会话内容（ID 保留）。
func (s *Session) Clear() {
	s.data = map[string]any{}
	s.dirty = true
}

// All 返回全部数据。
func (s *Session) All() map[string]any { return s.data }

// Destroy 销毁会话：删除服务端数据并让客户端 Cookie 失效。
func (s *Session) Destroy() {
	s.data = map[string]any{}
	s.dirty = true
	s.gone = true
}

// Commit 把会话写回存储并同步 Cookie。
//
// 必须在写响应体之前调用，否则 Set-Cookie 不会生效。
func (s *Session) Commit(ctx context.Context, w http.ResponseWriter, r *http.Request) error {
	if s.gone {
		if err := s.m.store.Destroy(ctx, s.id); err != nil {
			return err
		}
		s.clearCookie(w)
		return nil
	}

	if !s.dirty {
		// 未修改也要续期，避免用户活跃却被登出
		if !s.isNew {
			return s.m.store.Write(ctx, s.id, s.data, s.m.opt.TTL)
		}
		return nil
	}

	if err := s.m.store.Write(ctx, s.id, s.data, s.m.opt.TTL); err != nil {
		return err
	}
	s.setCookie(w, r)
	s.dirty = false
	s.isNew = false
	return nil
}

func (s *Session) setCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.m.opt.Cookie,
		Value:    s.id,
		Path:     s.m.opt.Path,
		Domain:   s.m.opt.Domain,
		MaxAge:   int(s.m.opt.TTL.Seconds()),
		HttpOnly: true,
		Secure:   s.m.opt.Secure || r.TLS != nil,
		SameSite: s.m.opt.SameSite,
	})
}

func (s *Session) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.m.opt.Cookie,
		Value:    "",
		Path:     s.m.opt.Path,
		Domain:   s.m.opt.Domain,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.m.opt.Secure,
		SameSite: s.m.opt.SameSite,
	})
}

// ErrInvalidID 表示会话 ID 格式不合法。
var ErrInvalidID = errors.New("session: invalid id")

func validID(id string) bool {
	if len(id) != idLength {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func newID() string {
	var b [idLength / 2]byte
	// crypto/rand.Read 自 Go 1.24 起不返回错误（失败直接 panic），故忽略返回。
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// ── 内存驱动 ────────────────────────────────────────────────────────

type memEntry struct {
	data   map[string]any
	expire time.Time
}

// Memory 是进程内会话存储。重启即失效，适合开发与单机。
type Memory struct {
	mu        sync.RWMutex
	data      map[string]memEntry
	stop      chan struct{}
	startOnce sync.Once
}

// NewMemory 创建内存会话存储。
func NewMemory() *Memory {
	return &Memory{data: map[string]memEntry{}, stop: make(chan struct{})}
}

// startJanitor 低频清扫过期会话（每分钟一次），惰性启动：
// 首次 Write 才拉起，Close 停止。过期条目此前只在同 ID 再写入时被覆盖，
// 长驻进程里「访客会话」会无限堆积。
func (m *Memory) startJanitor() {
	m.startOnce.Do(func() {
		go func() {
			t := time.NewTicker(time.Minute)
			defer t.Stop()
			for {
				select {
				case <-m.stop:
					return
				case <-t.C:
					now := time.Now()
					m.mu.Lock()
					for id, e := range m.data {
						if !e.expire.IsZero() && now.After(e.expire) {
							delete(m.data, id)
						}
					}
					m.mu.Unlock()
				}
			}
		}()
	})
}

// Read 读取会话数据。
//
// 返回的是副本：存储的 map 绝不越过锁边界。同一会话 ID 的并发请求
// （前端并发 AJAX 的常态）各自改自己的副本、Commit 时整体写回
// （last-write-wins，与 file/redis 驱动语义一致）——直接返回引用
// 会是 -race 必抓的数据竞争。命中过期条目时顺带清除。
func (m *Memory) Read(_ context.Context, id string) (map[string]any, error) {
	m.mu.RLock()
	e, ok := m.data[id]
	expired := ok && !e.expire.IsZero() && time.Now().After(e.expire)
	m.mu.RUnlock()

	if !ok {
		return nil, nil
	}
	if expired {
		m.mu.Lock()
		// 升级写锁后复查，避免误删刚被并发续期的条目
		if cur, still := m.data[id]; still && !cur.expire.IsZero() && time.Now().After(cur.expire) {
			delete(m.data, id)
		}
		m.mu.Unlock()
		return nil, nil
	}
	return maps.Clone(e.data), nil
}

// Write 写入会话数据。存副本——写入后调用方继续持有原 map 也不会
// 与存储层产生共享。
func (m *Memory) Write(_ context.Context, id string, data map[string]any, ttl time.Duration) error {
	m.startJanitor()
	var exp time.Time
	if ttl > 0 {
		exp = time.Now().Add(ttl)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[id] = memEntry{data: maps.Clone(data), expire: exp}
	return nil
}

// Destroy 删除会话。
func (m *Memory) Destroy(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, id)
	return nil
}

// Close 停止后台清扫。
func (m *Memory) Close() error {
	select {
	case <-m.stop:
	default:
		close(m.stop)
	}
	return nil
}
