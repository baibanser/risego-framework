package cache

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ── 内存驱动 ────────────────────────────────────────────────────────

type memItem struct {
	tag     string
	data    []byte
	expire  time.Time
	decoded any // 首次 Get 解码后驻留；标量不可变，map/slice 由调用方约定只读
}

// Memory 是进程内缓存。多实例部署时不共享，适合开发和单机场景。
//
// Get 会把首次解码的结果驻留在条目里（memItem.decoded）：此前每次命中
// 都要走一遍 JSON 解码，热缓存的 CPU 开销翻倍还产生大量 GC 垃圾。
// 注意语义差异：驻留后多次 Get 返回同一引用（file/redis 驱动每次
// 都是新鲜解码）——调用方应把取回的值当只读，改动会被下一次 Get 看见。
type Memory struct {
	mu        sync.RWMutex
	data      map[string]memItem
	stop      chan struct{}
	startOnce sync.Once
}

// NewMemory 创建内存缓存。
func NewMemory() *Memory {
	return &Memory{data: map[string]memItem{}, stop: make(chan struct{})}
}

// startJanitor 低频清扫过期条目（每分钟一次），惰性启动，Close 停止。
// 永不过期的键依旧常驻（无上界），但带 TTL 的键不会再靠「恰好被读到」
// 才消失——长驻进程里没人再访问的缓存此前只能等进程重启。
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
					for k, it := range m.data {
						if !it.expire.IsZero() && now.After(it.expire) {
							delete(m.data, k)
						}
					}
					m.mu.Unlock()
				}
			}
		}()
	})
}

// Get 读取缓存。
func (m *Memory) Get(_ context.Context, key string) (any, bool, error) {
	m.mu.RLock()
	item, ok := m.data[key]
	m.mu.RUnlock()

	if !ok {
		return nil, false, nil
	}
	if expired(item.expire) {
		m.mu.Lock()
		delete(m.data, key)
		m.mu.Unlock()
		return nil, false, nil
	}

	if item.decoded != nil {
		return item.decoded, true, nil
	}

	// 与 file / redis 驱动走同一条编解码路径：
	// 否则同一个值在内存驱动下是结构体、在 redis 下是 map，
	// 换驱动就会踩类型断言的坑。
	v, err := decode(item.tag, item.data)
	if err != nil {
		return nil, false, err
	}

	// 解码结果驻留：decode 对标量每次都是新值（无共享风险），
	// 对 map/slice 则共享引用（见类型注释的只读约定）。
	m.mu.Lock()
	if cur, still := m.data[key]; still && cur.expire.Equal(item.expire) {
		cur.decoded = v
		m.data[key] = cur
	}
	m.mu.Unlock()
	return v, true, nil
}

// Set 写入缓存。ttl <= 0 表示永不过期。
func (m *Memory) Set(_ context.Context, key string, value any, ttl time.Duration) error {
	m.startJanitor()
	tag, data, err := encode(value)
	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[key] = memItem{tag: tag, data: data, expire: expireAt(ttl)}
	return nil
}

// Has 判断键是否存在且未过期。
func (m *Memory) Has(ctx context.Context, key string) (bool, error) {
	_, ok, err := m.Get(ctx, key)
	return ok, err
}

// Delete 删除键。
func (m *Memory) Delete(_ context.Context, keys ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range keys {
		delete(m.data, k)
	}
	return nil
}

// Clear 清空缓存。
func (m *Memory) Clear(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data = map[string]memItem{}
	return nil
}

// Increment 自增。非整数值视为 0。
func (m *Memory) Increment(ctx context.Context, key string, delta int64) (int64, error) {
	m.startJanitor()
	m.mu.Lock()
	defer m.mu.Unlock()

	var cur int64
	var prevExpire time.Time
	item, ok := m.data[key]
	if ok && !expired(item.expire) {
		prevExpire = item.expire
		if v, err := decode(item.tag, item.data); err == nil {
			cur = toInt64(v)
		}
	}

	cur += delta

	tag, data, err := encode(cur)
	if err != nil {
		return 0, err
	}
	// 保留原条目的 TTL：带过期时间的计数器自增一次就变成永生键，
	// 是典型的「限流窗口永远不复位」事故源。不存在或已过期的键视为新计数器。
	m.data[key] = memItem{tag: tag, data: data, expire: prevExpire}
	return cur, nil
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

// ── 文件驱动 ────────────────────────────────────────────────────────

// File 把缓存写到文件。跨进程共享（同一台机器），适合单机多进程。
type File struct {
	dir string
	mu  sync.Mutex // 保护 Increment 的读改写
}

// fileEntry 是落盘格式。
type fileEntry struct {
	Key    string `json:"k"`
	Tag    string `json:"t"`
	Data   []byte `json:"d"`
	Expire int64  `json:"e"` // UnixNano，0 表示永不过期
}

// NewFile 创建文件缓存。
func NewFile(dir string) (*File, error) {
	if dir == "" {
		dir = "runtime/cache"
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("cache: create dir: %w", err)
	}
	return &File{dir: dir}, nil
}

func (f *File) path(key string) string {
	sum := sha1.Sum([]byte(key))
	return filepath.Join(f.dir, hex.EncodeToString(sum[:])+".cache")
}

// Get 读取缓存。
func (f *File) Get(_ context.Context, key string) (any, bool, error) {
	raw, err := os.ReadFile(f.path(key))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}

	var e fileEntry
	if err := json.Unmarshal(raw, &e); err != nil {
		return nil, false, nil // 文件损坏视同未命中
	}
	if e.Key != key {
		return nil, false, nil // 哈希碰撞保护
	}
	if e.Expire > 0 && time.Now().UnixNano() > e.Expire {
		_ = os.Remove(f.path(key))
		return nil, false, nil
	}

	v, err := decode(e.Tag, e.Data)
	if err != nil {
		return nil, false, err
	}
	return v, true, nil
}

// Set 写入缓存。
func (f *File) Set(_ context.Context, key string, value any, ttl time.Duration) error {
	tag, data, err := encode(value)
	if err != nil {
		return err
	}

	e := fileEntry{Key: key, Tag: tag, Data: data}
	if at := expireAt(ttl); !at.IsZero() {
		e.Expire = at.UnixNano()
	}

	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return f.writeEntry(key, raw)
}

// writeEntry 原子写缓存文件。
//
// 唯一临时文件而不是固定 path+".tmp"：同一键的并发 Set 会交错使用
// 同一个 tmp 路径——A rename 把 B 的内容移走，B rename 时 ENOENT
// 直接报错（与 session.File 同源，实测 32 路并发 28 路失败）。
// CreateTemp 每次独立文件，rename 原子性恢复。
// 0600：缓存内容可能含业务敏感数据，同机其他用户不应可读。
func (f *File) writeEntry(key string, raw []byte) error {
	tmp, err := os.CreateTemp(f.dir, "*.cache-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // rename 成功后是无害 no-op
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return err
	}
	return os.Rename(tmpName, f.path(key))
}

// Has 判断键是否存在。
func (f *File) Has(ctx context.Context, key string) (bool, error) {
	_, ok, err := f.Get(ctx, key)
	return ok, err
}

// Delete 删除键。
func (f *File) Delete(_ context.Context, keys ...string) error {
	for _, k := range keys {
		if err := os.Remove(f.path(k)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// Clear 清空目录下所有缓存文件。
func (f *File) Clear(_ context.Context) error {
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".cache") {
			continue
		}
		if err := os.Remove(filepath.Join(f.dir, e.Name())); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// Increment 自增。多进程同时自增不保证原子（文件驱动没有跨进程锁）。
//
// TTL 语义与 Memory.Increment 一致：保留原条目的过期时间——带过期
// 的计数器自增一次就变成永生键，是「限流窗口永远不复位」的典型事故
// （审查 T4-CF-1）。不存在或已过期的键视为新计数器（无 TTL）。
func (f *File) Increment(ctx context.Context, key string, delta int64) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	var cur int64
	var prevExpire int64
	if raw, err := os.ReadFile(f.path(key)); err == nil {
		var e fileEntry
		if json.Unmarshal(raw, &e) == nil && e.Key == key {
			if e.Expire == 0 || time.Now().UnixNano() <= e.Expire {
				if v, err := decode(e.Tag, e.Data); err == nil {
					cur = toInt64(v)
				}
				prevExpire = e.Expire
			}
		}
	}

	cur += delta
	tag, data, err := encode(cur)
	if err != nil {
		return 0, err
	}
	e := fileEntry{Key: key, Tag: tag, Data: data, Expire: prevExpire}
	raw, err := json.Marshal(e)
	if err != nil {
		return 0, err
	}
	return cur, f.writeEntry(key, raw)
}

// Close 释放资源（文件驱动无需处理）。
func (f *File) Close() error { return nil }

func toInt64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case uint64:
		return int64(x)
	case float64:
		return int64(x)
	case string:
		var n int64
		_, err := fmt.Sscanf(x, "%d", &n)
		if err == nil {
			return n
		}
	}
	return 0
}
