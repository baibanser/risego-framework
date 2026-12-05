package rise_test

import (
	"os"
	"path/filepath"
	"testing"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/config"
)

func writeConfig(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config", "app.yaml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBoot(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `
app:
  name: demo
  env: local
  debug: true
  addr: 127.0.0.1:9999
log:
  level: debug
`)

	app := rise.New()
	if err := app.Boot(rise.WithBasePath(dir)); err != nil {
		t.Fatalf("Boot 失败: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	if got := app.Config().String("app.name"); got != "demo" {
		t.Fatalf("配置未加载: %q", got)
	}
	if !app.IsDebug() {
		t.Fatal("debug 未生效")
	}
	if got := app.Config().String("app.addr"); got != "127.0.0.1:9999" {
		t.Fatalf("app.addr 未加载: %q", got)
	}

	// 容器已装配
	for _, name := range []string{"app", "config", "log"} {
		if !app.Container().Has(name) {
			t.Fatalf("容器缺少服务 %q", name)
		}
	}

	// 包级默认实例已切换
	if got := config.String("app.name"); got != "demo" {
		t.Fatalf("默认配置实例未切换: %q", got)
	}

	// 幂等
	if err := app.Boot(); err != nil {
		t.Fatalf("重复 Boot 应无副作用: %v", err)
	}
}

// 生产环境开启调试必须拒绝启动。
func TestBootRejectsDebugInProduction(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `
app:
  env: production
  debug: true
`)

	app := rise.New()
	err := app.Boot(rise.WithBasePath(dir))
	if err == nil {
		t.Fatal("生产 + debug 应返回错误")
	}
}

// 没有 config 目录时也能启动（全部走默认值）。
func TestBootWithoutConfig(t *testing.T) {
	dir := t.TempDir()

	app := rise.New()
	if err := app.Boot(rise.WithBasePath(dir)); err != nil {
		t.Fatalf("无配置目录不应失败: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	if app.IsDebug() {
		t.Fatal("默认不应开启 debug")
	}
	// 日志目录应被创建（首次写入时）
	if app.Log() == nil {
		t.Fatal("日志器未初始化")
	}
}
