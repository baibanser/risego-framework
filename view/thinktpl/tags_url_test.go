package thinktpl_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/view/thinktpl"
)

// ── {url} 标签 ────────────────────────────────────────────────────────

// fakeBuilder 模拟 rise.URL 的行为：路径参数替换 + 剩余参数拼查询串。
// 这里只验证 {url} 标签与 builder 的契约，不复制真实路由实现。
func fakeBuilder(name string, params map[string]any) string {
	paths := map[string]string{
		"post.read": "/post/:id",
		"home":      "/",
	}
	p, ok := paths[name]
	if !ok {
		return ""
	}
	rest := map[string]any{}
	for k, v := range params {
		rest[k] = v
	}
	if strings.Contains(p, ":id") {
		id, ok := rest["id"]
		if !ok {
			return ""
		}
		p = strings.ReplaceAll(p, ":id", fmt.Sprint(id))
		delete(rest, "id")
	}
	if len(rest) == 0 {
		return p
	}
	q := "?"
	first := true
	for k, v := range rest {
		if !first {
			q += "&"
		}
		q += k + "=" + fmt.Sprint(v)
		first = false
	}
	return p + q
}

// renderURL 设置 builder 后渲染模板，返回输出。
func renderURL(t *testing.T, tpl string, data map[string]any) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(tpl), 0o644); err != nil {
		t.Fatal(err)
	}
	thinktpl.SetURLBuilder(fakeBuilder)
	out, err := thinktpl.New(dir).String("index", data)
	if err != nil {
		t.Fatalf("渲染失败: %v（模板: %s）", err, tpl)
	}
	return out
}

// 无参数：直接输出路由路径。
func TestTagURLNoParams(t *testing.T) {
	got := renderURL(t, `<a href="{url name="home"}">首页</a>`, nil)
	if got != `<a href="/">首页</a>` {
		t.Fatalf("实际 %q", got)
	}
}

// 字面量参数与变量参数混合。
func TestTagURLParams(t *testing.T) {
	tpl := `<a href="{url name="post.read" id="$post.id" tab="info"}">详情</a>`
	data := map[string]any{"post": map[string]any{"id": 42}}

	got := renderURL(t, tpl, data)
	want := `<a href="/post/42?tab=info">详情</a>`
	if got != want {
		t.Fatalf("实际 %q，期望 %q", got, want)
	}
}

// 循环里的变量参数（作用域变量，不是根数据）。
func TestTagURLScopeVar(t *testing.T) {
	tpl := `{volist name="posts" id="p"}{url name="post.read" id="$p.id"};{/volist}`
	data := map[string]any{"posts": []any{
		map[string]any{"id": 1},
		map[string]any{"id": 2},
	}}

	got := renderURL(t, tpl, data)
	if got != "/post/1;/post/2;" {
		t.Fatalf("实际 %q", got)
	}
}

// builder 未注入时输出空串（渲染不能 500）。
func TestTagURLNoBuilder(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"),
		[]byte(`[{url name="home"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	thinktpl.SetURLBuilder(nil)
	out, err := thinktpl.New(dir).String("index", nil)
	if err != nil {
		t.Fatalf("builder 缺失不应报错: %v", err)
	}
	if out != "[]" {
		t.Fatalf("builder 未注入应输出空链接，实际 %q", out)
	}
}

// 路由名不存在：builder 返回空串，模板渲染为空链接。
func TestTagURLUnknownRoute(t *testing.T) {
	got := renderURL(t, `[x:{url name="no.such"}]`, nil)
	if got != "[x:]" {
		t.Fatalf("未知路由应输出空串，实际 %q", got)
	}
}

// 缺 name 属性：编译期报错，不静默。
func TestTagURLMissingName(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"),
		[]byte(`{url id="1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	thinktpl.SetURLBuilder(fakeBuilder)
	_, err := thinktpl.New(dir).String("index", nil)
	if err == nil || !strings.Contains(err.Error(), "name") {
		t.Fatalf("缺 name 应编译报错，实际 %v", err)
	}
}

// name 是变量：显式拒绝（编译期报错）。
func TestTagURLVarName(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"),
		[]byte(`{url name="$route"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	thinktpl.SetURLBuilder(fakeBuilder)
	_, err := thinktpl.New(dir).String("index", nil)
	if err == nil || !strings.Contains(err.Error(), "字面量") {
		t.Fatalf("变量路由名应编译报错，实际 %v", err)
	}
}
