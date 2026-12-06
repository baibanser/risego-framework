package thinktpl_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/view/thinktpl"
)

// ── {token} 标签 ──────────────────────────────────────────────────────

// renderToken 渲染含 {token} 的模板。
func renderToken(t *testing.T, tpl string, data map[string]any) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(tpl), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := thinktpl.New(dir).String("index", data)
	if err != nil {
		t.Fatalf("渲染失败: %v（模板: %s）", err, tpl)
	}
	return out
}

// 正常输出：隐藏域包含令牌值。
func TestTagToken(t *testing.T) {
	got := renderToken(t, `<form method="post">{token}</form>`, map[string]any{
		"__token__": "a1b2c3d4",
	})
	want := `<form method="post"><input type="hidden" name="__token__" value="a1b2c3d4"></form>`
	if got != want {
		t.Fatalf("实际 %q，期望 %q", got, want)
	}
}

// 数据里没有令牌：整个输入框不输出——裸 Render 忘传令牌时问题可见，
// 而不是渲染一个必然提交失败的空令牌输入框。
func TestTagTokenMissing(t *testing.T) {
	got := renderToken(t, `[{token}]`, map[string]any{"other": 1})
	if got != "[]" {
		t.Fatalf("缺令牌应输出空，实际 %q", got)
	}
	got = renderToken(t, `[{token}]`, nil)
	if got != "[]" {
		t.Fatalf("nil 数据应输出空，实际 %q", got)
	}
}

// 不接受属性：字段名固定，与 csrf 包的常量对齐。
func TestTagTokenWithAttrs(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"),
		[]byte(`{token name="x"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := thinktpl.New(dir).String("index", nil)
	if err == nil || !strings.Contains(err.Error(), "token") {
		t.Fatalf("带属性应编译报错，实际 %v", err)
	}
}
