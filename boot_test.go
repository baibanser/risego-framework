package rise_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/cache"
	"github.com/baibanser/risego-framework/config"
	"github.com/baibanser/risego-framework/log"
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

// WithDebug(true) 覆盖配置里的 debug=false。
func TestWithDebugOverridesConfig(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `
app:
  env: local
  debug: false
`)

	app := rise.New()
	if err := app.Boot(rise.WithBasePath(dir), rise.WithDebug(true)); err != nil {
		t.Fatalf("Boot 失败: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	if !app.IsDebug() {
		t.Fatal("WithDebug(true) 应覆盖配置里的 debug=false")
	}
}

// 显式 false 也必须覆盖配置——落回「零值兜底」就做不到这一点。
func TestWithDebugFalseOverridesConfig(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `
app:
  env: local
  debug: true
`)

	app := rise.New()
	if err := app.Boot(rise.WithBasePath(dir), rise.WithDebug(false)); err != nil {
		t.Fatalf("Boot 失败: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	if app.IsDebug() {
		t.Fatal("WithDebug(false) 应覆盖配置里的 debug=true")
	}
}

// 生产环境：WithDebug 是显式 opt-in，放行（打 Warn 留痕）；配置里的 debug=true 仍拒绝。
func TestWithDebugOptInAllowsProduction(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `
app:
  env: production
  debug: false
`)

	app := rise.New()
	if err := app.Boot(rise.WithBasePath(dir), rise.WithDebug(true)); err != nil {
		t.Fatalf("生产环境显式 WithDebug(true) 应放行: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	if !app.IsDebug() {
		t.Fatal("生产环境 WithDebug(true) 未生效")
	}
}

// 生产环境 + 配置 debug=true + 显式 WithDebug(false)：按显式值关闭，不触发守卫。
func TestWithDebugFalseClearsProductionGuard(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `
app:
  env: production
  debug: true
`)

	app := rise.New()
	if err := app.Boot(rise.WithBasePath(dir), rise.WithDebug(false)); err != nil {
		t.Fatalf("显式 WithDebug(false) 应覆盖配置并放行: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	if app.IsDebug() {
		t.Fatal("WithDebug(false) 应关闭 debug")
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

// 缓存与会话驱动按配置装配，相对目录解析到项目根。
func TestBootCacheAndSession(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `
app:
  name: demo
  debug: true
cache:
  driver: file
  dir: runtime/cache
session:
  driver: memory
  ttl: 30m
  cookie: DEMO_SID
`)

	app := rise.New()
	if err := app.Boot(rise.WithBasePath(dir)); err != nil {
		t.Fatalf("Boot 失败: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	if _, ok := app.Cache().(*cache.File); !ok {
		t.Fatalf("cache 驱动应为 file，实际 %T", app.Cache())
	}
	// 目录应建在项目根下，而不是进程 cwd
	if _, err := os.Stat(filepath.Join(dir, "runtime", "cache")); err != nil {
		t.Fatalf("缓存目录未按 basePath 解析: %v", err)
	}

	if got := app.Sessions().TTL(); got != 30*time.Minute {
		t.Fatalf("session.ttl 未生效: %v", got)
	}
	if got := app.Sessions().CookieName(); got != "DEMO_SID" {
		t.Fatalf("session.cookie 未生效: %q", got)
	}
}

// 未知驱动必须在启动期报错，而不是运行时才暴露。
func TestBootUnknownDrivers(t *testing.T) {
	cases := []string{
		"cache:\n  driver: nosuch\n",
		"session:\n  driver: nosuch\n",
	}

	for _, body := range cases {
		dir := t.TempDir()
		writeConfig(t, dir, "app:\n  debug: true\n"+body)

		app := rise.New()
		if err := app.Boot(rise.WithBasePath(dir)); err == nil {
			t.Fatalf("未知驱动应报错: %s", body)
		}
	}
}

// redis 驱动走完整装配链路（连不上则跳过）。
func TestBootWithRedisDrivers(t *testing.T) {
	probe := cache.NewRedis(cache.RedisOptions{Addr: "127.0.0.1:6379", Prefix: "risego:test:probe:"})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := probe.Ping(ctx); err != nil {
		t.Skipf("跳过：redis 不可用 (%v)", err)
	}
	_ = probe.Close()

	dir := t.TempDir()
	writeConfig(t, dir, `
app:
  debug: true
cache:
  driver: redis
  redis:
    addr: 127.0.0.1:6379
    prefix: "risego:test:boot:"
session:
  driver: redis
  redis:
    addr: 127.0.0.1:6379
    prefix: "risego:test:boot:sess:"
`)

	app := rise.New()
	if err := app.Boot(rise.WithBasePath(dir)); err != nil {
		t.Fatalf("Boot 失败: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	if _, ok := app.Cache().(*cache.Redis); !ok {
		t.Fatalf("cache 驱动应为 redis，实际 %T", app.Cache())
	}

	// 写一条缓存，确认真的落到 redis
	if err := app.Cache().Set(ctx, "k", "v", time.Minute); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := app.Cache().Get(ctx, "k"); !ok || v != "v" {
		t.Fatalf("redis 缓存读写失败: %#v", v)
	}

	// 会话管理器应能完成一次写入
	s, err := app.Sessions().Load(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	s.Set("uid", 1)
	w := httptest.NewRecorder()
	if err := s.Commit(ctx, w, httptest.NewRequest(http.MethodGet, "/", nil)); err != nil {
		t.Fatalf("redis 会话写入失败: %v", err)
	}
}

// 端口被占用时必须返回明确的错误，而不是先打「已启动」再失败。
func TestRunPortInUse(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	app := rise.New()
	app.SetConfig(config.New()).SetLogger(log.Discard())

	err = app.Run(ln.Addr().String())
	if err == nil {
		t.Fatal("端口被占用时应返回错误")
	}
	if !strings.Contains(err.Error(), "监听") {
		t.Fatalf("错误信息应说明监听失败: %v", err)
	}
}
