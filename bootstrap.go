package rise

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/baibanser/risego-framework/cache"
	"github.com/baibanser/risego-framework/config"
	"github.com/baibanser/risego-framework/session"
)

// buildCache 按配置创建缓存驱动。
//
// 驱动选择放在配置里，是为了让同一份代码在开发（memory）与生产（redis）之间
// 只改一个 yaml 字段。
func buildCache(cfg *config.Config, basePath string) (cache.Store, error) {
	driver := cfg.String("cache.driver", "memory")

	switch driver {
	case "", "memory":
		return cache.NewMemory(), nil

	case "file":
		return cache.NewFile(resolveDir(basePath, cfg.String("cache.dir", "runtime/cache")))

	case "redis":
		r := cache.NewRedis(cache.RedisOptions{
			Addr:     cfg.String("cache.redis.addr", "127.0.0.1:6379"),
			Password: cfg.String("cache.redis.password"),
			DB:       cfg.Int("cache.redis.db", 0),
			Prefix:   cfg.String("cache.redis.prefix", "risego:"),
		})

		// 启动期探测一次：连不上就不要假装可用
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := r.Ping(ctx); err != nil {
			_ = r.Close()
			return nil, fmt.Errorf("redis %s 不可用: %w", cfg.String("cache.redis.addr", "127.0.0.1:6379"), err)
		}
		return r, nil
	}

	return nil, fmt.Errorf("未知的 cache.driver: %q（可选 memory / file / redis）", driver)
}

// buildSessions 按配置创建会话管理器。
func buildSessions(cfg *config.Config, basePath string) (*session.Manager, error) {
	driver := cfg.String("session.driver", "file")

	var store session.Store
	switch driver {
	case "memory":
		m := session.NewMemory()
		// 0 = 不限制；显式配置为 0 时交给调用方自己承担 DoS 风险
		if n := cfg.Int("session.max_entries", session.DefaultMaxEntries); n > 0 {
			m.SetMaxEntries(n)
		}
		store = m

	case "", "file":
		f, err := session.NewFile(resolveDir(basePath, cfg.String("session.dir", "runtime/session")))
		if err != nil {
			return nil, err
		}
		store = f

	case "redis":
		r := session.NewRedis(session.RedisOptions{
			Addr:     cfg.String("session.redis.addr", cfg.String("cache.redis.addr", "127.0.0.1:6379")),
			Password: cfg.String("session.redis.password", cfg.String("cache.redis.password")),
			DB:       cfg.Int("session.redis.db", cfg.Int("cache.redis.db", 0)),
			Prefix:   cfg.String("session.redis.prefix", "risego:session:"),
		})

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := r.Ping(ctx); err != nil {
			_ = r.Close()
			return nil, fmt.Errorf("redis 不可用: %w", err)
		}
		store = r

	default:
		return nil, fmt.Errorf("未知的 session.driver: %q（可选 memory / file / redis）", driver)
	}

	ttl := cfg.Duration("session.ttl", session.DefaultTTL)
	cookie := cfg.String("session.cookie", session.DefaultCookie)
	path := cfg.String("session.path", "/")
	secure := cfg.Bool("session.secure", false)

	return session.NewManager(store, func(o *session.Options) {
		o.Cookie = cookie
		o.TTL = ttl
		o.Path = path
		o.Secure = secure
	}), nil
}

// resolveDir 把配置里的相对目录解析到项目根目录下。
//
// 配置写 "runtime/cache" 时，行为不应取决于进程从哪个目录启动。
func resolveDir(basePath, dir string) string {
	if dir == "" || filepath.IsAbs(dir) {
		return dir
	}
	return filepath.Join(basePath, dir)
}
