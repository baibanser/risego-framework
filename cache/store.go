package cache

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ── 内存驱动 ────────────────────────────────────────────────────────

type memItem struct {
	tag    string
	data   []byte
	expire time.Time
}

// Memory 是进程内缓存。多实例部署时不共享，适合开发和单机场景。
type Memory struct {
	mu   sync.RWMutex
	data map[string]memItem
}

// NewMemory 创建内存缓存。
func NewMemory() *Memory {
	return &Memory{data: map[string]memItem{}}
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

	// 与 file / redis 驱动走同一条编解码路径：
	// 否则同一个值在内存驱动下是结构体、在 redis 下是 map，
	// 换驱动就会踩类型断言的坑。
	v, err := decode(item.tag, item.data)
	if err != nil {
		return nil, false, err
	}
	return v, true, nil
}

// Set 写入缓存。ttl <= 0 表示永不过期。
func (m *Memory) Set(_ context.Context, key string, value any, ttl time.Duration) error {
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
	m.mu.Lock()
	defer m.mu.Unlock()

	var cur int64
	if item, ok := m.data[key]; ok && !expired(item.expire) {
		if v, err := decode(item.tag, item.data); err == nil {
			cur = toInt64(v)
		}
	}

	cur += delta

	tag, data, err := encode(cur)
	if err != nil {
		return 0, err
	}
	m.data[key] = memItem{tag: tag, data: data}
	return cur, nil
}

// Close 释放资源（内存驱动无需处理）。
func (m *Memory) Close() error { return nil }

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
	if err := os.MkdirAll(dir, 0o755); err != nil {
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

	// 先写临时文件再原子重命名，避免读到半个文件
	tmp := f.path(key) + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, f.path(key))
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
func (f *File) Increment(ctx context.Context, key string, delta int64) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	var cur int64
	if v, ok, err := f.Get(ctx, key); err == nil && ok {
		cur = toInt64(v)
	}

	cur += delta
	if err := f.Set(ctx, key, cur, 0); err != nil {
		return 0, err
	}
	return cur, nil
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

var errNotInteger = errors.New("cache: value is not an integer")
