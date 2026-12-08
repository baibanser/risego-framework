package config_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/baibanser/risego-framework/config"
)

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadAndGet(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "app.yaml", `
app:
  name: risego
  debug: true
  addr: 127.0.0.1:9000
  ttl: 5s
`)
	writeFile(t, dir, "database.yaml", `
database:
  host: 127.0.0.1
  port: 5432
  pool:
    max: 20
`)

	c := config.New()
	if err := c.LoadDir(dir); err != nil {
		t.Fatal(err)
	}

	if got := c.String("app.name"); got != "risego" {
		t.Fatalf("app.name want risego got %q", got)
	}
	if !c.Bool("app.debug") {
		t.Fatal("app.debug 应为 true")
	}
	if got := c.Int("database.port"); got != 5432 {
		t.Fatalf("database.port want 5432 got %d", got)
	}
	if got := c.Int("database.pool.max"); got != 20 {
		t.Fatalf("嵌套读取失败: %d", got)
	}
	if got := c.Duration("app.ttl"); got != 5*time.Second {
		t.Fatalf("app.ttl want 5s got %v", got)
	}

	// 缺失键返回默认值
	if got := c.Int("database.missing", 99); got != 99 {
		t.Fatalf("默认值未生效: %d", got)
	}
	if _, ok := c.Get("database.missing"); ok {
		t.Fatal("缺失键不应返回 ok")
	}
}

// 后加载的文件覆盖先加载的（按文件名排序）。
func TestFileOrderOverride(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "1_app.yaml", "app:\n  name: first\n")
	writeFile(t, dir, "2_override.yaml", "app:\n  name: second\n")

	c := config.New()
	if err := c.LoadDir(dir); err != nil {
		t.Fatal(err)
	}
	if got := c.String("app.name"); got != "second" {
		t.Fatalf("覆盖失败，got %q", got)
	}
}

// 环境变量按「点路径 → 大写下划线」覆盖，并按原类型转换。
func TestApplyEnv(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "app.yaml", `
app:
  name: base-name
  debug: false
  port: 8000
`)

	c := config.New()
	if err := c.LoadDir(dir); err != nil {
		t.Fatal(err)
	}

	t.Setenv("APP_DEBUG", "true")
	t.Setenv("APP_PORT", "9090")
	t.Setenv("RISE_APP_NAME", "from-prefix")

	c.ApplyEnv("RISE")

	if !c.Bool("app.debug") {
		t.Fatal("APP_DEBUG 未生效")
	}
	if got := c.Int("app.port"); got != 9090 {
		t.Fatalf("APP_PORT 未生效: %d", got)
	}
	if got := c.String("app.name"); got != "from-prefix" {
		t.Fatalf("带前缀的环境变量未生效: %q", got)
	}
}

type dbConfig struct {
	Host string `yaml:"host"`
	Port int    `yaml:"port"`
}

func TestUnmarshal(t *testing.T) {
	c := config.New()
	c.Merge(map[string]any{
		"database": map[string]any{"host": "10.0.0.1", "port": 5433},
	})

	var cfg dbConfig
	if err := c.Unmarshal("database", &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "10.0.0.1" || cfg.Port != 5433 {
		t.Fatalf("绑定失败: %+v", cfg)
	}

	if err := c.Unmarshal("nothing", &cfg); err == nil {
		t.Fatal("缺失键应返回错误")
	}
}

func TestSetAndMissingDir(t *testing.T) {
	c := config.New()
	if err := c.LoadDir(filepath.Join(t.TempDir(), "not-exist")); err != nil {
		t.Fatalf("配置目录不存在不应报错: %v", err)
	}

	c.Set("a.b.c", 1)
	if got := c.Int("a.b.c"); got != 1 {
		t.Fatalf("Set 后读取失败: %d", got)
	}
}

func TestLoadEnvFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	writeFile(t, dir, ".env", `
# comment
APP_ENV=production
APP_KEY="secret-key"
EXPORTED=1
`)

	if err := config.LoadEnvFile(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		os.Unsetenv("APP_ENV")
		os.Unsetenv("APP_KEY")
	})

	if got := os.Getenv("APP_KEY"); got != "secret-key" {
		t.Fatalf("引号未剥离: %q", got)
	}
	if got := os.Getenv("APP_ENV"); got != "production" {
		t.Fatalf("APP_ENV 未加载: %q", got)
	}
}

// ── T3 回归（审查 C-B）───────────────────────────────────────────────

// C-B 回归：JSON 配置里数字布尔（encoding/json 解析为 float64）
// 不得双向失真——1 为真、0 为假。
func TestBoolNumericValues(t *testing.T) {
	c := config.New()
	c.Merge(map[string]any{
		"db": map[string]any{"ssl": float64(1), "debug": float64(0)},
	})
	if !c.Bool("db.ssl", false) {
		t.Fatal("float64(1) 应为 true")
	}
	if c.Bool("db.debug", true) {
		t.Fatal("float64(0) 应为 false（不得吃默认值）")
	}
}

// ── CT2 回归：Get 出口快照 + Set/Merge 入站防别名 ─────────────────────

// Get 命中子树返回深拷贝：调用方无锁改动不得污染配置树。
func TestGetSubtreeReturnsSnapshot(t *testing.T) {
	c := config.New()
	c.Merge(map[string]any{
		"database": map[string]any{
			"host": "127.0.0.1",
			"pool": map[string]any{"max": 20},
		},
	})

	sub, ok := c.Get("database")
	if !ok {
		t.Fatal("应命中 database 子树")
	}
	m := sub.(map[string]any)
	m["host"] = "hacked"
	m["pool"].(map[string]any)["max"] = 0

	if got := c.String("database.host"); got != "127.0.0.1" {
		t.Fatalf("修改返回的子树不应穿透，got %q", got)
	}
	if got := c.Int("database.pool.max"); got != 20 {
		t.Fatalf("嵌套层修改不应穿透，got %d", got)
	}
}

// 含 map 的切片同样返回副本。
func TestGetListReturnsSnapshot(t *testing.T) {
	c := config.New()
	c.Merge(map[string]any{
		"servers": []any{
			map[string]any{"host": "a", "port": 1},
			map[string]any{"host": "b", "port": 2},
		},
	})

	sub, ok := c.Get("servers")
	if !ok {
		t.Fatal("应命中 servers")
	}
	list := sub.([]any)
	list[0].(map[string]any)["host"] = "hacked"

	got, _ := c.Get("servers")
	if got.([]any)[0].(map[string]any)["host"] != "a" {
		t.Fatal("切片内嵌 map 的修改不应穿透")
	}
}

// Set 写入的容器被拷贝：调用方保留引用再改不影响配置树。
func TestSetClonesInput(t *testing.T) {
	c := config.New()
	input := map[string]any{"host": "127.0.0.1", "pool": map[string]any{"max": 5}}
	c.Set("database", input)

	input["host"] = "hacked"
	input["pool"].(map[string]any)["max"] = 0

	if got := c.String("database.host"); got != "127.0.0.1" {
		t.Fatalf("Set 后改调用方 map 不应穿透，got %q", got)
	}
	if got := c.Int("database.pool.max"); got != 5 {
		t.Fatalf("Set 后改嵌套 map 不应穿透，got %d", got)
	}
}

// Merge 传入含切片的结构同样拷贝（切片不做 map 递归，走 cloneValue）。
func TestMergeClonesSliceInput(t *testing.T) {
	c := config.New()
	input := map[string]any{
		"servers": []any{map[string]any{"host": "a"}},
	}
	c.Merge(input)

	input["servers"].([]any)[0].(map[string]any)["host"] = "hacked"

	got, _ := c.Get("servers")
	if got.([]any)[0].(map[string]any)["host"] != "a" {
		t.Fatal("Merge 后改调用方切片不应穿透")
	}
}

// Unmarshal 绑定的结构体与配置树隔离（Get 快照保证）。
func TestUnmarshalIsolatedFromTree(t *testing.T) {
	c := config.New()
	c.Merge(map[string]any{
		"database": map[string]any{"host": "10.0.0.1", "port": 5433},
	})

	var cfg dbConfig
	if err := c.Unmarshal("database", &cfg); err != nil {
		t.Fatal(err)
	}
	// 直接拿子树引用改（模拟调用方越权），Unmarshal 结果不得随之漂移
	sub, _ := c.Get("database")
	sub.(map[string]any)["host"] = "hacked"
	if cfg.Host != "10.0.0.1" {
		t.Fatalf("Unmarshal 结果应隔离于后续树变动，got %q", cfg.Host)
	}
}

// 并发读写不得出现数据竞争（go test -race 验证；Get 出口快照是前提）。
func TestConcurrentReadWrite(t *testing.T) {
	c := config.New()
	c.Merge(map[string]any{
		"app": map[string]any{"name": "risego", "tags": []any{"a", "b"}},
	})

	done := make(chan struct{})
	for i := 0; i < 8; i++ {
		go func(i int) {
			defer func() { done <- struct{}{} }()
			for j := 0; j < 500; j++ {
				if i%2 == 0 {
					_, _ = c.Get("app")
					_ = c.String("app.name")
					sub, _ := c.Get("app.tags")
					_ = sub.([]any)
				} else {
					c.Set("app.name", fmt.Sprintf("v%d", j))
					c.Merge(map[string]any{"app": map[string]any{"seq": j}})
				}
			}
		}(i)
	}
	for i := 0; i < 8; i++ {
		<-done
	}
}
