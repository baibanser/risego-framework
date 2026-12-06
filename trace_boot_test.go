package rise_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/trace"
)

// bootTraceApp 起一个带指定 app.yaml 的应用并注册一个 HTML 页面。
func bootTraceApp(t *testing.T, cfg string) *rise.App {
	t.Helper()
	dir := t.TempDir()
	writeConfig(t, dir, cfg)

	app := rise.New()
	if err := app.Boot(rise.WithBasePath(dir)); err != nil {
		t.Fatalf("Boot 失败: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	app.Get("/page", func(c *rise.Context) (any, error) {
		return "<html><body>hello</body></html>", nil
	})
	return app
}

func getBody(t *testing.T, app *rise.App, path string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	return rec.Body.String()
}

// app.trace=true 且 debug：面板自动挂载，出现在 HTML 底部。
func TestTraceAutoMount(t *testing.T) {
	app := bootTraceApp(t, `
app:
  name: demo
  env: local
  debug: true
  trace: true
`)
	body := getBody(t, app, "/page")
	if !strings.Contains(body, `id="rise-trace"`) {
		t.Fatal("app.trace=true 且 debug 时面板未挂载")
	}
	if !strings.Contains(body, "hello") {
		t.Fatal("面板注入破坏了原响应内容")
	}
}

// app.trace=true 但 debug=false：不挂载（生产环境不受影响）。
func TestTraceNotMountedWithoutDebug(t *testing.T) {
	app := bootTraceApp(t, `
app:
  name: demo
  env: local
  debug: false
  trace: true
`)
	if strings.Contains(getBody(t, app, "/page"), `id="rise-trace"`) {
		t.Fatal("debug=false 时不应挂载面板")
	}
}

// 未配置 app.trace：不挂载。
func TestTraceNotMountedByDefault(t *testing.T) {
	app := bootTraceApp(t, `
app:
  name: demo
  env: local
  debug: true
`)
	if strings.Contains(getBody(t, app, "/page"), `id="rise-trace"`) {
		t.Fatal("未配置 app.trace 时不应挂载面板")
	}
}

// API 项目（返回 JSON）：面板只注入 HTML 响应，JSON 不被污染。
func TestTraceLeavesJSONUntouched(t *testing.T) {
	app := bootTraceApp(t, `
app:
  name: demo
  env: local
  debug: true
  trace: true
`)
	app.Get("/api", func(c *rise.Context) (any, error) {
		return map[string]any{"ok": true}, nil
	})
	body := getBody(t, app, "/api")
	if strings.Contains(body, "rise-trace") {
		t.Fatal("JSON 响应不应被注入面板")
	}
	if !strings.Contains(body, `"ok":true`) {
		t.Fatal("JSON 响应内容异常: " + body)
	}
}

// database.log_sql=true：自动挂载的面板显示 SQL 原文；默认只显示表名。
// 一个键管「开发期要不要暴露 SQL 明细」这个语义——日志与面板联动。
func TestTraceLogSQLFromConfig(t *testing.T) {
	const secretSQL = `SELECT phone FROM users WHERE phone = '13800138000'`

	mkApp := func(cfg string) *rise.App {
		app := bootTraceApp(t, cfg)
		app.Get("/sql", func(c *rise.Context) (any, error) {
			// 模拟驱动观测回调（与真实 DB 层同一条转发链路）
			trace.DBObserver()(c.Request.Context(), secretSQL, nil, time.Millisecond, nil)
			return "<html><body>ok</body></html>", nil
		})
		return app
	}

	// 默认：面板在，SQL 原文被隐藏（只显示表名）
	app := mkApp(`
app:
  name: demo
  env: local
  debug: true
  trace: true
`)
	if body := getBody(t, app, "/sql"); strings.Contains(body, "13800138000") {
		t.Fatal("默认面板不应显示 SQL 原文（隐私）")
	}

	// log_sql=true：面板显示 SQL 原文
	app2 := mkApp(`
app:
  name: demo
  env: local
  debug: true
  trace: true
database:
  host: 127.0.0.1
  log_sql: true
`)
	if body := getBody(t, app2, "/sql"); !strings.Contains(body, "13800138000") {
		t.Fatal("database.log_sql=true 时面板应显示 SQL 原文")
	}
}
