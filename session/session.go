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
	m        *Manager
	id       string
	oldID    string // 轮换前的旧 ID，Commit 时销毁其服务端记录
	data     map[string]any
	dirty    bool
	isNew    bool
	gone     bool // 已销毁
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

// Regenerate 轮换会话 ID，数据保留。登录成功、提权、改密码后调用——
// 会话固定的标准防线：认证状态变化前后的两个会话 ID 不再有继承关系。
//
// 旧记录在 Commit 时销毁，客户端收到新 Cookie；轮换本身标记 dirty，
// 保证本次请求必然落盘并重发 Cookie（即便数据一个键都没改）。
func (s *Session) Regenerate() {
	if s.gone {
		return
	}
	// 新建会话（isNew）没有已落盘的旧记录，无需保留旧 ID；
	// 只对「从存储里加载出来的」会话记旧 ID，且连着轮换两次只销毁第一个。
	if !s.isNew && s.oldID == "" {
		s.oldID = s.id
	}
	s.id = newID()
	s.dirty = true
}

// Commit 把会话写回存储并同步 Cookie。
//
// 必须在写响应体之前调用，否则 Set-Cookie 不会生效。
func (s *Session) Commit(ctx context.Context, w http.ResponseWriter, r *http.Request) error {
	// 轮换过的会话先销毁旧记录：新旧两个 ID 短暂并存的话，
	// 旧 ID（可能已被攻击者预埋）仍然可用，轮换就失去意义。
	if s.oldID != "" {
		if err := s.m.store.Destroy(ctx, s.oldID); err != nil {
			return err
		}
		s.oldID = ""
	}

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
//
// 条目数有上限（MaxEntries，默认 100k）：csrf 中间件会对每个不带 Cookie
// 的请求惰性建会话，serve() 又对每个请求 commitSession——没有上限的话，
// 攻击者发无 Cookie 的 GET 就能在 TTL 窗口内打爆内存。达到上限时先清
// 过期条目，仍满则按「过期时间最早」驱逐（等价于最久不活跃的会话）。
type Memory struct {
	mu         sync.RWMutex
	data       map[string]memEntry
	stop       chan struct{}
	startOnce  sync.Once
	maxEntries int
}

// DefaultMaxEntries 是内存会话存储的默认条目上限。
const DefaultMaxEntries = 100000

// NewMemory 创建内存会话存储。
func NewMemory() *Memory {
	return &Memory{data: map[string]memEntry{}, stop: make(chan struct{}), maxEntries: DefaultMaxEntries}
}

// SetMaxEntries 设置条目上限（0 表示不限制）。须在首笔写入前调用。
func (m *Memory) SetMaxEntries(n int) { m.maxEntries = n }

// LenForTest 返回当前条目数（仅测试探针用）。
func (m *Memory) LenForTest() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.data)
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
// 与存储层产生共享。条目数到达上限时先清过期，仍满则驱逐最久不活跃的条目。
func (m *Memory) Write(_ context.Context, id string, data map[string]any, ttl time.Duration) error {
	m.startJanitor()
	var exp time.Time
	if ttl > 0 {
		exp = time.Now().Add(ttl)
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.maxEntries > 0 && len(m.data) >= m.maxEntries {
		if _, exists := m.data[id]; !exists {
			m.evictLocked()
		}
	}

	m.data[id] = memEntry{data: maps.Clone(data), expire: exp}
	return nil
}

// evictLocked 在锁内做驱逐：先清已过期条目，仍满则按过期时间升序
// 驱逐最早到期的（TTL 固定时即「最久未续期」= 最不活跃的会话）。
// 至少腾出一个空位，保证本次写入能落地。
func (m *Memory) evictLocked() {
	now := time.Now()
	for id, e := range m.data {
		if !e.expire.IsZero() && now.After(e.expire) {
			delete(m.data, id)
		}
	}
	if len(m.data) < m.maxEntries {
		return
	}

	// 找过期时间最早的一批：逐条扫描取最小者，删到腾出空位为止。
	// O(n) 每次驱逐，但只在满载时发生，且 min-scan 避免了堆的常驻开销。
	for len(m.data) >= m.maxEntries {
		victim := ""
		var victimExp time.Time
		for id, e := range m.data {
			if victim == "" || e.expire.Before(victimExp) {
				victim, victimExp = id, e.expire
			}
		}
		if victim == "" {
			return
		}
		delete(m.data, victim)
	}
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
