// Package cache 提供缓存抽象与三种驱动（memory / file / redis）。
//
//	cache.Set(ctx, "user:1", user, 10*time.Minute)
//	v, ok, _ := cache.Get(ctx, "user:1")
//
// 对应 ThinkPHP 的 Cache::set / Cache::get。
package cache

import (
	"context"
	"errors"
	"sync"
	"time"
)

// ErrCacheMiss 表示键不存在或已过期。
var ErrCacheMiss = errors.New("cache: key not found")

// Store 是缓存驱动接口。
//
// Get 未命中时返回 (nil, false, nil)，而不是错误——未命中不是异常。
type Store interface {
	Get(ctx context.Context, key string) (any, bool, error)
	Set(ctx context.Context, key string, value any, ttl time.Duration) error
	Has(ctx context.Context, key string) (bool, error)
	Delete(ctx context.Context, keys ...string) error
	Clear(ctx context.Context) error
	Increment(ctx context.Context, key string, delta int64) (int64, error)
	Close() error
}

// Option 是驱动的可选参数。
type Option func(*options)

type options struct {
	dir    string
	prefix string
}

// WithDir 设置 file 驱动的目录。
func WithDir(dir string) Option { return func(o *options) { o.dir = dir } }

// WithPrefix 设置 redis 驱动的键前缀。
func WithPrefix(p string) Option { return func(o *options) { o.prefix = p } }

// ── 默认实例（对应 ThinkPHP 的 Cache 门面）────────────────────────────

var (
	defMu sync.RWMutex
	def   Store
)

// SetDefault 设置包级函数使用的缓存。
func SetDefault(s Store) {
	defMu.Lock()
	def = s
	defMu.Unlock()
}

// Default 返回默认缓存（未设置时使用进程内内存缓存）。
func Default() Store {
	defMu.RLock()
	s := def
	defMu.RUnlock()
	if s != nil {
		return s
	}

	defMu.Lock()
	defer defMu.Unlock()
	if def == nil {
		def = NewMemory()
	}
	return def
}

// Get 从默认缓存读取。
func Get(ctx context.Context, key string) (any, bool, error) { return Default().Get(ctx, key) }

// Set 写入默认缓存。ttl <= 0 表示永不过期。
func Set(ctx context.Context, key string, value any, ttl time.Duration) error {
	return Default().Set(ctx, key, value, ttl)
}

// Delete 从默认缓存删除。
func Delete(ctx context.Context, keys ...string) error { return Default().Delete(ctx, keys...) }

// Remember 读缓存，未命中时调用 fn 生成并写入（对应 TP 的 remember）。
func Remember(ctx context.Context, key string, ttl time.Duration, fn func() (any, error)) (any, error) {
	if v, ok, err := Get(ctx, key); err == nil && ok {
		return v, nil
	}

	v, err := fn()
	if err != nil {
		return nil, err
	}
	if err := Set(ctx, key, v, ttl); err != nil {
		return v, err
	}
	return v, nil
}

// ── 内部 ────────────────────────────────────────────────────────────

func newOptions(opts []Option) options {
	o := options{dir: "runtime/cache", prefix: "risego:"}
	for _, fn := range opts {
		fn(&o)
	}
	return o
}

// expired 判断过期时间是否已到（零值表示永不过期）。
func expired(at time.Time) bool {
	return !at.IsZero() && time.Now().After(at)
}

// expireAt 由 ttl 算出过期时间。
func expireAt(ttl time.Duration) time.Time {
	if ttl <= 0 {
		return time.Time{}
	}
	return time.Now().Add(ttl)
}
