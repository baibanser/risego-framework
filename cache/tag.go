package cache

import (
	"context"
	"fmt"
	"time"
)

// ── 标签（对应 ThinkPHP 的 Cache::tag）───────────────────────────────
//
// 用法：
//
//	cache.Tag(store, "user_1").Set(ctx, "profile", data, time.Hour)
//	cache.Tag(store, "user_1").Clear(ctx) // 一次清掉该标签下的所有键
//
// 典型场景：同一份数据散布在多个缓存键里（列表页缓存、详情页缓存、
// 导出文件缓存），数据更新时要一起失效——逐个 Delete 会漏，标签聚合
// 就是给「按业务失效」一个抓手。
//
// 实现走装饰器而不是改驱动接口：Store 是用户可实现的公开接口，
// 加方法等于破坏所有第三方驱动；而标签索引本身就是「用缓存存缓存」，
// 任何 Store 都能承载，不需要驱动配合。

// tagPrefix 是标签索引键的前缀。加前缀是为了与业务键隔离——
// 用户缓存键叫什么都有可能，索引键撞上业务键会把数据当成索引清掉。
const tagPrefix = "__rise_tag__:"

// Tagged 绑定了一个或多个标签的缓存操作入口。
//
// 同一个键可以挂多个标签（TP 的 tag('a,b') 语义）：任一标签 Clear
// 都会删掉这个键。
type Tagged struct {
	store Store
	tags  []string
}

// Tag 返回绑定标签的缓存操作入口。
//
//	names 支持传多个标签，键会同时注册到每个标签下。
func Tag(s Store, names ...string) *Tagged {
	if s == nil {
		s = Default()
	}
	return &Tagged{store: s, tags: names}
}

// TagDefault 用默认缓存绑定标签（对应包级函数的便利形式）。
func TagDefault(names ...string) *Tagged {
	return Tag(Default(), names...)
}

// Set 写入缓存并把键登记到所有绑定的标签下。
//
// 登记失败不吞掉：索引写不进去意味着将来 Clear 清不到这个键，
// 静默的话调用方会在「以为失效了、其实还在」的问题上耗一整天。
func (t *Tagged) Set(ctx context.Context, key string, value any, ttl time.Duration) error {
	if err := t.store.Set(ctx, key, value, ttl); err != nil {
		return err
	}
	for _, tag := range t.tags {
		if err := t.indexAdd(ctx, tag, key); err != nil {
			return fmt.Errorf("cache: register %q to tag %q: %w", key, tag, err)
		}
	}
	return nil
}

// Get 读取缓存（与标签无关，透传驱动）。
func (t *Tagged) Get(ctx context.Context, key string) (any, bool, error) {
	return t.store.Get(ctx, key)
}

// Has 判断键是否存在（透传驱动）。
func (t *Tagged) Has(ctx context.Context, key string) (bool, error) {
	return t.store.Has(ctx, key)
}

// Remember 读缓存，未命中时调用 fn 生成并写入（带标签登记）。
func (t *Tagged) Remember(ctx context.Context, key string, ttl time.Duration, fn func() (any, error)) (any, error) {
	if v, ok, err := t.store.Get(ctx, key); err == nil && ok {
		return v, nil
	}

	v, err := fn()
	if err != nil {
		return nil, err
	}
	if err := t.Set(ctx, key, v, ttl); err != nil {
		return v, err
	}
	return v, nil
}

// Clear 清掉所有绑定标签下的键，并删除标签索引本身。
//
// 键不存在时驱动层是无害的 no-op：键自然过期后索引里留下的
// 「僵尸登记」不需要额外清理机制。
func (t *Tagged) Clear(ctx context.Context) error {
	for _, tag := range t.tags {
		keys := t.indexKeys(ctx, tag)

		if len(keys) > 0 {
			if err := t.store.Delete(ctx, keys...); err != nil {
				return fmt.Errorf("cache: clear tag %q: %w", tag, err)
			}
		}
		if err := t.store.Delete(ctx, tagPrefix+tag); err != nil {
			return fmt.Errorf("cache: remove index of tag %q: %w", tag, err)
		}
	}
	return nil
}

// indexAdd 把键登记进标签索引。
//
// 索引本身存在同一个 Store 里（值是键名列表），读改写不是原子的：
// 并发 Set 同一标签可能丢登记。与 TP 的行为一致——标签失效场景
// 几乎都是「数据更新后清缓存」，单线程写索引是常态，为此引入
// 分布式锁得不偿失。
func (t *Tagged) indexAdd(ctx context.Context, tag, key string) error {
	keys := t.indexKeys(ctx, tag)
	for _, k := range keys {
		if k == key {
			return nil // 已登记，幂等
		}
	}
	return t.store.Set(ctx, tagPrefix+tag, append(keys, key), 0)
}

// indexKeys 读出标签索引里的键列表。
//
// Store 的编解码跨驱动统一走 JSON 路径，[]string 取回是 []any——
// 统一按字符串收拢，驱动差异在这里消失。
func (t *Tagged) indexKeys(ctx context.Context, tag string) []string {
	v, ok, err := t.store.Get(ctx, tagPrefix+tag)
	if err != nil || !ok {
		return nil
	}

	list, ok := v.([]any)
	if !ok {
		return nil // 索引损坏视同空索引，不拖垮业务写入
	}

	out := make([]string, 0, len(list))
	for _, item := range list {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}
