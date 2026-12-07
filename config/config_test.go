package config_test

import (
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
