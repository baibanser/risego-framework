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
	mu   sync.RWMutex
	data map[string]memEntry
}

// NewMemory 创建内存会话存储。
func NewMemory() *Memory {
	return &Memory{data: map[string]memEntry{}}
}

// Read 读取会话数据。
func (m *Memory) Read(_ context.Context, id string) (map[string]any, error) {
	m.mu.RLock()
	e, ok := m.data[id]
	m.mu.RUnlock()

	if !ok || (!e.expire.IsZero() && time.Now().After(e.expire)) {
		return nil, nil
	}
	return e.data, nil
}

// Write 写入会话数据。
func (m *Memory) Write(_ context.Context, id string, data map[string]any, ttl time.Duration) error {
	var exp time.Time
	if ttl > 0 {
		exp = time.Now().Add(ttl)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[id] = memEntry{data: data, expire: exp}
	return nil
}

// Destroy 删除会话。
func (m *Memory) Destroy(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, id)
	return nil
}

// Close 释放资源。
func (m *Memory) Close() error { return nil }
