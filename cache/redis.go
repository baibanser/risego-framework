package cache

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisOptions 是 redis 驱动的连接参数。
type RedisOptions struct {
	Addr     string // 默认 127.0.0.1:6379
	Password string
	DB       int
	Prefix   string // 键前缀，默认 risego:
}

// Redis 是基于 go-redis 的缓存驱动，适合多实例共享。
type Redis struct {
	client *redis.Client
	prefix string
}

var _ Store = (*Redis)(nil)

// NewRedis 创建 redis 缓存。
func NewRedis(o RedisOptions) *Redis {
	if o.Addr == "" {
		o.Addr = "127.0.0.1:6379"
	}
	if o.Prefix == "" {
		o.Prefix = "risego:"
	}
	return &Redis{
		client: redis.NewClient(&redis.Options{
			Addr:     o.Addr,
			Password: o.Password,
			DB:       o.DB,
		}),
		prefix: o.Prefix,
	}
}

// Client 暴露底层客户端，便于使用 list/hash 等高级结构。
func (r *Redis) Client() *redis.Client { return r.client }

// Get 读取缓存。
func (r *Redis) Get(ctx context.Context, key string) (any, bool, error) {
	raw, err := r.client.Get(ctx, r.prefix+key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if len(raw) == 0 {
		return nil, false, nil
	}

	tag := string(raw[:1])
	if isTag(tag) {
		v, err := decode(tag, raw[1:])
		return v, err == nil, err
	}

	// 无标签：来自 INCRBY 的纯数字
	if n, err := strconv.ParseInt(string(raw), 10, 64); err == nil {
		return n, true, nil
	}
	return string(raw), true, nil
}

// Set 写入缓存。
//
// 整数不带标签（纯十进制），这样 INCRBY 才能原子自增；
// 其余类型带一字节类型标签，保证原样取回。
func (r *Redis) Set(ctx context.Context, key string, value any, ttl time.Duration) error {
	tag, data, err := encode(value)
	if err != nil {
		return err
	}

	var payload []byte
	if tag == tInt {
		payload = data
	} else {
		payload = make([]byte, 0, len(data)+1)
		payload = append(payload, tag...)
		payload = append(payload, data...)
	}

	return r.client.Set(ctx, r.prefix+key, payload, ttl).Err()
}

// Has 判断键是否存在。
func (r *Redis) Has(ctx context.Context, key string) (bool, error) {
	n, err := r.client.Exists(ctx, r.prefix+key).Result()
	return n > 0, err
}

// Delete 删除键。
func (r *Redis) Delete(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	full := make([]string, len(keys))
	for i, k := range keys {
		full[i] = r.prefix + k
	}
	return r.client.Del(ctx, full...).Err()
}

// Clear 只清空本框架前缀下的键，不动同一个库里的其他数据。
func (r *Redis) Clear(ctx context.Context) error {
	var cursor uint64
	for {
		keys, next, err := r.client.Scan(ctx, cursor, r.prefix+"*", 200).Result()
		if err != nil {
			return err
		}
		if len(keys) > 0 {
			if err := r.client.Del(ctx, keys...).Err(); err != nil {
				return err
			}
		}
		cursor = next
		if cursor == 0 {
			return nil
		}
	}
}

// Increment 原子自增。
//
// 注意：键若已存在且不是整数（例如存了结构体），INCRBY 会报错。
// 计数器请直接用 Increment 创建。
func (r *Redis) Increment(ctx context.Context, key string, delta int64) (int64, error) {
	return r.client.IncrBy(ctx, r.prefix+key, delta).Result()
}

// Close 关闭连接。
func (r *Redis) Close() error { return r.client.Close() }

// Ping 检查连通性，供启动期健康检查使用。
func (r *Redis) Ping(ctx context.Context) error { return r.client.Ping(ctx).Err() }

func isTag(s string) bool {
	if len(s) != 1 {
		return false
	}
	switch s {
	case tNil, tString, tInt, tUint, tFloat, tBool, tBytes, tJSON:
		return true
	}
	return false
}
