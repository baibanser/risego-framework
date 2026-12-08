// Package config 提供配置加载与点语法读取。
//
// 对应 ThinkPHP 的 config 目录 + Config::get('app.app_debug')：
//
//	config/
//	  app.yaml
//	  database.yaml
//
//	c.String("app.name")
//	c.Int("database.port", 5432)
//	c.Unmarshal("database", &dbCfg)
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gopkg.in/yaml.v3"
)

// Config 是一棵可并发读的配置树。
type Config struct {
	mu   sync.RWMutex
	tree map[string]any
}

// New 创建空配置。
func New() *Config {
	return &Config{tree: map[string]any{}}
}

// LoadDir 加载目录下全部 .yaml/.yml/.json（按文件名排序，后者覆盖前者）。
func (c *Config) LoadDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil // 没有 config 目录不算错误
		}
		return err
	}

	var files []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".yaml", ".yml", ".json":
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(files)

	for _, f := range files {
		if err := c.LoadFile(f); err != nil {
			return err
		}
	}
	return nil
}

// LoadFile 加载单个配置文件。
func (c *Config) LoadFile(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("config: read %s: %w", path, err)
	}

	var m map[string]any
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		err = json.Unmarshal(raw, &m)
	default:
		err = yaml.Unmarshal(raw, &m)
	}
	if err != nil {
		return fmt.Errorf("config: parse %s: %w", path, err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	merge(c.tree, m)
	return nil
}

// Merge 合并一个配置片段（后写覆盖先写）。
//
// 传入的 map 与切片结构会被拷贝后入树，调用方保留引用再修改不会
// 穿透到配置树（审查 CT2 的入站方向）。
func (c *Config) Merge(m map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	merge(c.tree, m)
}

// Set 按点路径写入单个值。
//
// 写入的 map[string]any 与 []any 会被深拷贝——调用方保留引用再修改
// 不会穿透到配置树（审查 CT2 的入站方向）。
func (c *Config) Set(path string, v any) {
	c.mu.Lock()
	defer c.mu.Unlock()

	parts := strings.Split(path, ".")
	cur := c.tree
	for i, p := range parts {
		if i == len(parts)-1 {
			cur[p] = cloneValue(v)
			return
		}
		next, ok := cur[p].(map[string]any)
		if !ok {
			next = map[string]any{}
			cur[p] = next
		}
		cur = next
	}
}

// Get 按点路径读取。缺失返回 (nil, false)。
//
// 命中子树（map 或含 map 的切片）时返回深拷贝——调用方拿到的是快照而
// 不是内部树的引用，无锁改动不会污染配置（审查 CT2）。这也是热更新的
// 安全前提：读取方持有的旧快照不会在重载/写入时被原地改写。标量值零
// 拷贝直传，String/Int/Bool 等包装读取不受影响。
func (c *Config) Get(path string) (any, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	var cur any = c.tree
	for _, p := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = m[p]
		if !ok {
			return nil, false
		}
	}
	return cloneValue(cur), true
}

// String 读取字符串，缺失时返回默认值。
func (c *Config) String(path string, def ...string) string {
	if v, ok := c.Get(path); ok {
		switch x := v.(type) {
		case string:
			return x
		case int, int64, float64, bool:
			return fmt.Sprint(x)
		}
	}
	if len(def) > 0 {
		return def[0]
	}
	return ""
}

// Int 读取整数。
func (c *Config) Int(path string, def ...int) int {
	if v, ok := c.Get(path); ok {
		switch x := v.(type) {
		case int:
			return x
		case int64:
			return int(x)
		case float64:
			return int(x)
		case string:
			if n, err := strconv.Atoi(x); err == nil {
				return n
			}
		}
	}
	if len(def) > 0 {
		return def[0]
	}
	return 0
}

// Bool 读取布尔值。
//
// 数字按 C 惯例解释：0 为假、非 0 为真——JSON 配置（`{"ssl": 1}`）
// 经 encoding/json 解析后是 float64，缺这个分支的话双向失真
// （1 读成 default false、0 读成 default true，审查 T3-C-B）。
func (c *Config) Bool(path string, def ...bool) bool {
	if v, ok := c.Get(path); ok {
		switch x := v.(type) {
		case bool:
			return x
		case string:
			b, err := strconv.ParseBool(x)
			if err == nil {
				return b
			}
		case int:
			return x != 0
		case int64:
			return x != 0
		case float64:
			return x != 0
		}
	}
	if len(def) > 0 {
		return def[0]
	}
	return false
}

// Float 读取浮点数。
func (c *Config) Float(path string, def ...float64) float64 {
	if v, ok := c.Get(path); ok {
		switch x := v.(type) {
		case float64:
			return x
		case int:
			return float64(x)
		case int64:
			return float64(x)
		case string:
			if f, err := strconv.ParseFloat(x, 64); err == nil {
				return f
			}
		}
	}
	if len(def) > 0 {
		return def[0]
	}
	return 0
}

// Duration 读取时长，如 "5s" / "1m30s"。
func (c *Config) Duration(path string, def ...time.Duration) time.Duration {
	if v, ok := c.Get(path); ok {
		if s, ok := v.(string); ok {
			if d, err := time.ParseDuration(s); err == nil {
				return d
			}
		}
	}
	if len(def) > 0 {
		return def[0]
	}
	return 0
}

// Unmarshal 把某个子树绑定到结构体（使用 yaml tag）。
func (c *Config) Unmarshal(path string, dest any) error {
	v, ok := c.Get(path)
	if !ok {
		return fmt.Errorf("config: key %q not found", path)
	}
	raw, err := yaml.Marshal(v)
	if err != nil {
		return err
	}
	return yaml.Unmarshal(raw, dest)
}

// ApplyEnv 用环境变量覆盖配置。
//
// 键名规则：点路径 + 大写下划线，例如 app.debug → APP_DEBUG，
// 同时支持可选前缀，例如 RISE_APP_DEBUG。
//
// 只覆盖「配置里已存在」的键：环境变量负责改值，不负责新增结构，
// 这样拼错变量名不会悄悄创造出一个从未被读取的配置项。
func (c *Config) ApplyEnv(prefix string) {
	envs := map[string]string{}
	for _, kv := range os.Environ() {
		if i := strings.IndexByte(kv, '='); i > 0 {
			envs[kv[:i]] = kv[i+1:]
		}
	}
	if len(envs) == 0 {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	applyEnvNode(c.tree, "", envs, strings.ToUpper(prefix))
}

func applyEnvNode(node map[string]any, path string, envs map[string]string, prefix string) {
	for k, v := range node {
		key := k
		if path != "" {
			key = path + "." + k
		}

		if child, ok := v.(map[string]any); ok {
			applyEnvNode(child, key, envs, prefix)
			continue
		}

		name := strings.ToUpper(strings.ReplaceAll(key, ".", "_"))
		val, ok := envs[name]
		if !ok && prefix != "" {
			val, ok = envs[prefix+"_"+name]
		}
		if !ok {
			continue
		}
		node[k] = coerce(v, val)
	}
}

// coerce 按原值类型转换环境变量字符串。
func coerce(old any, s string) any {
	switch old.(type) {
	case bool:
		if b, err := strconv.ParseBool(s); err == nil {
			return b
		}
	case int, int64:
		if n, err := strconv.Atoi(s); err == nil {
			return n
		}
	case float64:
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return f
		}
	}
	return s
}

func merge(dst, src map[string]any) {
	for k, v := range src {
		if sm, ok := v.(map[string]any); ok {
			if dm, ok := dst[k].(map[string]any); ok {
				merge(dm, sm)
				continue
			}
			cp := map[string]any{}
			merge(cp, sm)
			dst[k] = cp
			continue
		}
		// 切片不做 map 递归，直接拷贝顶层——防止调用方保留切片引用
		// （如 []any{map[string]any{...}}）穿透到配置树
		dst[k] = cloneValue(v)
	}
}

// cloneValue 深拷贝配置值中的 map[string]any 与 []any（递归），解除
// 与配置树的引用别名；其余类型按值直传。
//
// yaml/json 解析产物只会是这两种容器，覆盖了配置树的实际形态；调用方
// 经 Set/Merge 塞进来的自定义切片类型（如 []string）按引用保留——
// 文档约定：写入后不要保留对容器内容的引用。
func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		cp := make(map[string]any, len(x))
		for k, vv := range x {
			cp[k] = cloneValue(vv)
		}
		return cp
	case []any:
		cp := make([]any, len(x))
		for i, vv := range x {
			cp[i] = cloneValue(vv)
		}
		return cp
	}
	return v
}

// ── 默认实例（对应 ThinkPHP 的 Config 门面）────────────────────────────

var current atomic.Pointer[Config]

// SetDefault 设置包级函数使用的配置实例。
func SetDefault(c *Config) { current.Store(c) }

// Default 返回默认配置，未初始化时返回空配置。
func Default() *Config {
	if c := current.Load(); c != nil {
		return c
	}
	empty := New()
	current.CompareAndSwap(nil, empty)
	return current.Load()
}

// Get 读取默认配置。
func Get(path string) (any, bool) { return Default().Get(path) }

// String 读取默认配置的字符串值。
func String(path string, def ...string) string { return Default().String(path, def...) }

// Int 读取默认配置的整数。
func Int(path string, def ...int) int { return Default().Int(path, def...) }

// Bool 读取默认配置的布尔值。
func Bool(path string, def ...bool) bool { return Default().Bool(path, def...) }

// Float 读取默认配置的浮点数。
func Float(path string, def ...float64) float64 { return Default().Float(path, def...) }

// Duration 读取默认配置的时长。
func Duration(path string, def ...time.Duration) time.Duration {
	return Default().Duration(path, def...)
}
