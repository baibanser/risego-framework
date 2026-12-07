package session

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// ── 文件驱动 ────────────────────────────────────────────────────────

// File 把会话写到文件，跨进程共享（同一台机器）。
//
// 后台 janitor 每分钟清扫已过期的 .sess 文件：过期文件此前只会在
// 「同 ID 再次被读/写」时删除——访客会话随请求堆积，磁盘占用在 TTL
// 窗口内无上界（csrf 惰性建会话 + 每请求 commit 会放大这一点）。
type File struct {
	dir       string
	stop      chan struct{}
	startOnce sync.Once
}

// fileData 是落盘格式。
type fileData struct {
	Data   map[string]any `json:"d"`
	Expire int64          `json:"e"` // UnixNano，0 表示不过期
}

// NewFile 创建文件会话存储。
func NewFile(dir string) (*File, error) {
	if dir == "" {
		dir = "runtime/session"
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("session: create dir: %w", err)
	}
	return &File{dir: dir, stop: make(chan struct{})}, nil
}

// startJanitor 惰性启动过期文件清扫（每分钟一次，首次 Write 时拉起）。
func (f *File) startJanitor() {
	f.startOnce.Do(func() {
		go func() {
			t := time.NewTicker(time.Minute)
			defer t.Stop()
			for {
				select {
				case <-f.stop:
					return
				case <-t.C:
					f.sweep()
				}
			}
		}()
	})
}

// sweep 清扫目录下已过期的会话文件。损坏文件（非法 JSON）也一并丢弃。
func (f *File) sweep() {
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		return
	}
	now := time.Now().UnixNano()
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sess") {
			continue
		}
		path := filepath.Join(f.dir, e.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var fd fileData
		if err := decodeJSON(raw, &fd); err != nil {
			_ = os.Remove(path)
			continue
		}
		if fd.Expire > 0 && now > fd.Expire {
			_ = os.Remove(path)
		}
	}
}

func (f *File) path(id string) (string, error) {
	if !validID(id) {
		return "", ErrInvalidID
	}
	return filepath.Join(f.dir, id+".sess"), nil
}

// Read 读取会话。
func (f *File) Read(_ context.Context, id string) (map[string]any, error) {
	path, err := f.path(id)
	if err != nil {
		return nil, err
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var fd fileData
	// 必须用 UseNumber 解码：否则 map[string]any 里的 int 会变成 float64
	if err := decodeJSON(raw, &fd); err != nil {
		_ = os.Remove(path) // 损坏文件直接丢弃
		return nil, nil
	}
	if fd.Expire > 0 && time.Now().UnixNano() > fd.Expire {
		_ = os.Remove(path)
		return nil, nil
	}
	return normalize(fd.Data), nil
}

// Write 写入会话。
func (f *File) Write(_ context.Context, id string, data map[string]any, ttl time.Duration) error {
	f.startJanitor()
	path, err := f.path(id)
	if err != nil {
		return err
	}

	fd := fileData{Data: data}
	if ttl > 0 {
		fd.Expire = time.Now().Add(ttl).UnixNano()
	}

	raw, err := json.Marshal(fd)
	if err != nil {
		return err
	}

	// 唯一临时文件而不是固定 path+".tmp"：同一会话 ID 的并发提交
	// （前端并发 AJAX 的常态）会交错使用同一个 tmp 路径——A 刚写完、
	// B 覆盖、A rename 把 B 的内容移走、B rename 时 ENOENT 直接报错
	// （实测 32 路并发 28 路失败）。CreateTemp 每次拿到独立文件，
	// rename 原子性恢复，输赢由文件系统裁决（last-write-wins）。
	tmp, err := os.CreateTemp(f.dir, id+".sess-*")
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
	return os.Rename(tmpName, path)
}

// Destroy 删除会话。
func (f *File) Destroy(_ context.Context, id string) error {
	path, err := f.path(id)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Close 释放资源：停止后台清扫。
func (f *File) Close() error {
	select {
	case <-f.stop:
	default:
		close(f.stop)
	}
	return nil
}

// ── Redis 驱动 ──────────────────────────────────────────────────────

// RedisOptions 是 redis 会话存储参数。
type RedisOptions struct {
	Addr     string
	Password string
	DB       int
	Prefix   string
}

// Redis 把会话存在 redis 里，适合多实例部署。
type Redis struct {
	client *redis.Client
	prefix string
}

// NewRedis 创建 redis 会话存储。
func NewRedis(o RedisOptions) *Redis {
	if o.Addr == "" {
		o.Addr = "127.0.0.1:6379"
	}
	if o.Prefix == "" {
		o.Prefix = "risego:session:"
	}
	return &Redis{
		client: redis.NewClient(&redis.Options{Addr: o.Addr, Password: o.Password, DB: o.DB}),
		prefix: o.Prefix,
	}
}

// Read 读取会话。
func (r *Redis) Read(ctx context.Context, id string) (map[string]any, error) {
	if !validID(id) {
		return nil, ErrInvalidID
	}

	raw, err := r.client.Get(ctx, r.prefix+id).Bytes()
	if err != nil {
		if err == redis.Nil {
			return nil, nil
		}
		return nil, err
	}

	var data map[string]any
	if err := decodeJSON(raw, &data); err != nil {
		return nil, nil
	}
	return normalize(data), nil
}

// Write 写入会话。
func (r *Redis) Write(ctx context.Context, id string, data map[string]any, ttl time.Duration) error {
	if !validID(id) {
		return ErrInvalidID
	}

	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return r.client.Set(ctx, r.prefix+id, raw, ttl).Err()
}

// Destroy 删除会话。
func (r *Redis) Destroy(ctx context.Context, id string) error {
	if !validID(id) {
		return ErrInvalidID
	}
	return r.client.Del(ctx, r.prefix+id).Err()
}

// Close 关闭连接。
func (r *Redis) Close() error { return r.client.Close() }

// Ping 检查连通性。
func (r *Redis) Ping(ctx context.Context) error { return r.client.Ping(ctx).Err() }

// ── 编解码 ──────────────────────────────────────────────────────────

// decodeJSON 用 UseNumber 解码，避免所有数字都变成 float64。
func decodeJSON(raw []byte, dest any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return dec.Decode(dest)
}

// normalize 把 json.Number 还原成 int64 或 float64。
//
// 会话里存 uid=1，取出来必须是 int64(1) 而不是 float64(1)，
// 否则调用方做类型断言会静默失败。
func normalize(data map[string]any) map[string]any {
	if data == nil {
		return nil
	}
	for k, v := range data {
		data[k] = normalizeValue(v)
	}
	return data
}

func normalizeValue(v any) any {
	switch x := v.(type) {
	case json.Number:
		s := x.String()
		if !strings.ContainsAny(s, ".eE") {
			if n, err := strconv.ParseInt(s, 10, 64); err == nil {
				return n
			}
		}
		if f, err := x.Float64(); err == nil {
			return f
		}
		return s
	case map[string]any:
		return normalize(x)
	case []any:
		for i := range x {
			x[i] = normalizeValue(x[i])
		}
		return x
	}
	return v
}
