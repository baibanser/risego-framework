package thinktpl_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/view/thinktpl"
)

// render 用临时目录里的单个模板渲染。
func render(t *testing.T, src string, data any) string {
	t.Helper()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	e := thinktpl.New(dir)
	out, err := e.String("index", data)
	if err != nil {
		t.Fatalf("渲染失败: %v（模板: %s）", err, src)
	}
	return out
}

func TestVariableOutput(t *testing.T) {
	data := map[string]any{
		"name": "张三",
		"user": map[string]any{"nickname": "小明", "age": 18},
		"list": []any{map[string]any{"title": "第一篇"}},
	}

	cases := []struct{ src, want string }{
		{"{$name}", "张三"},
		{"{$user.nickname}", "小明"},
		{"{$user.age}", "18"},
		{"{$list.0.title}", "第一篇"},
		{"{$missing}", ""},      // 缺失变量输出空
		{"{$user.missing}", ""}, // 中间缺失也不报错
		{"你好，{$name}！", "你好，张三！"},
	}

	for _, c := range cases {
		got := render(t, c.src, data)
		if strings.TrimSpace(got) != c.want {
			t.Fatalf("%s → want %q got %q", c.src, c.want, got)
		}
	}
}

func TestStructFields(t *testing.T) {
	type User struct {
		Nickname string
		Age      int
	}

	out := render(t, "{$u.Nickname}-{$u.nickname}-{$u.Age}", map[string]any{
		"u": User{Nickname: "小明", Age: 20},
	})
	if !strings.Contains(out, "小明-小明-20") {
		t.Fatalf("结构体取值不符: %q", out)
	}
}

func TestFilters(t *testing.T) {
	data := map[string]any{"name": "", "title": "hello", "pwd": "123456"}

	cases := []struct{ src, want string }{
		{"{$name|default='游客'}", "游客"},
		{"{$title|upper}", "HELLO"},
		{"{$pwd|md5}", "e10adc3949ba59abbe56e057f20f883e"},
	}

	for _, c := range cases {
		got := render(t, c.src, data)
		if strings.TrimSpace(got) != c.want {
			t.Fatalf("%s → want %q got %q", c.src, c.want, got)
		}
	}
}

func TestFunctionCall(t *testing.T) {
	got := render(t, "{:date('Y-m-d', $t)}", map[string]any{"t": "2026-12-06 10:00:00"})
	if strings.TrimSpace(got) != "2026-12-06" {
		t.Fatalf("日期格式化不符: %q", got)
	}

	got = render(t, "{:upper('abc')}", nil)
	if strings.TrimSpace(got) != "ABC" {
		t.Fatalf("函数调用不符: %q", got)
	}
}

func TestVolist(t *testing.T) {
	src := `{volist name="list" id="vo"}{$i}:{$vo.name};{/volist}`
	data := map[string]any{
		"list": []any{
			map[string]any{"name": "a"},
			map[string]any{"name": "b"},
			map[string]any{"name": "c"},
		},
	}

	got := render(t, src, data)
	// ThinkPHP 的序号从 1 开始
	if got != "1:a;2:b;3:c;" {
		t.Fatalf("volist 输出不符: %q", got)
	}
}

func TestVolistNested(t *testing.T) {
	src := `{volist name="groups" id="g"}{$g.name}[{volist name="g.items" id="it"}{$it}{/volist}]{/volist}`
	data := map[string]any{
		"groups": []any{
			map[string]any{"name": "A", "items": []any{"x", "y"}},
			map[string]any{"name": "B", "items": []any{"z"}},
		},
	}

	got := render(t, src, data)
	if got != "A[xy]B[z]" {
		t.Fatalf("嵌套 volist 输出不符: %q", got)
	}
}

func TestForeach(t *testing.T) {
	src := `{foreach $list as $k=>$v}{$k}={$v};{/foreach}`
	data := map[string]any{"list": map[string]any{"a": 1, "b": 2}}

	got := render(t, src, data)
	if got != "a=1;b=2;" {
		t.Fatalf("foreach 输出不符: %q", got)
	}
}

func TestIfCondition(t *testing.T) {
	cases := []struct {
		src  string
		data map[string]any
		want string
	}{
		{`{if condition="$age gt 18"}成年{else/}未成年{/if}`, map[string]any{"age": 20}, "成年"},
		{`{if condition="$age gt 18"}成年{else/}未成年{/if}`, map[string]any{"age": 10}, "未成年"},
		{`{if condition="$a eq 'x' and $b gt 1"}Y{else/}N{/if}`, map[string]any{"a": "x", "b": 2}, "Y"},
		{`{if condition="$a eq 'x' and $b gt 1"}Y{else/}N{/if}`, map[string]any{"a": "x", "b": 0}, "N"},
		{`{if condition="not $ok"}否{else/}是{/if}`, map[string]any{"ok": false}, "否"},
		{`{if condition="($a gt 1 or $b gt 1)"}有{else/}无{/if}`, map[string]any{"a": 0, "b": 5}, "有"},
		{`{if condition="$vip"}VIP{/if}`, map[string]any{"vip": true}, "VIP"},
	}

	for _, c := range cases {
		got := strings.TrimSpace(render(t, c.src, c.data))
		if got != c.want {
			t.Fatalf("%s → want %q got %q", c.src, c.want, got)
		}
	}
}

func TestElseIf(t *testing.T) {
	src := `{if condition="$n eq 1"}一{elseif condition="$n eq 2" /}二{else/}其他{/if}`
	cases := map[int]string{1: "一", 2: "二", 9: "其他"}

	for n, want := range cases {
		got := strings.TrimSpace(render(t, src, map[string]any{"n": n}))
		if got != want {
			t.Fatalf("n=%d want %q got %q", n, want, got)
		}
	}
}

func TestCompareTags(t *testing.T) {
	cases := []struct {
		src  string
		data map[string]any
		want string
	}{
		{`{eq name="status" value="1"}开启{/eq}`, map[string]any{"status": 1}, "开启"},
		{`{eq name="status" value="1"}开启{/eq}`, map[string]any{"status": 2}, ""},
		{`{neq name="status" value="1"}关闭{/neq}`, map[string]any{"status": 2}, "关闭"},
		{`{gt name="n" value="10"}大{/gt}`, map[string]any{"n": 20}, "大"},
		{`{elt name="n" value="10"}小{/elt}`, map[string]any{"n": 10}, "小"},
	}

	for _, c := range cases {
		got := strings.TrimSpace(render(t, c.src, c.data))
		if got != c.want {
			t.Fatalf("%s → want %q got %q", c.src, c.want, got)
		}
	}
}

func TestEmptyTag(t *testing.T) {
	cases := []struct {
		src  string
		data map[string]any
		want string
	}{
		{`{empty name="list"}没有数据{/empty}`, map[string]any{"list": []any{}}, "没有数据"},
		{`{notempty name="list"}有数据{/notempty}`, map[string]any{"list": []any{1}}, "有数据"},
	}

	for _, c := range cases {
		got := strings.TrimSpace(render(t, c.src, c.data))
		if got != c.want {
			t.Fatalf("%s → want %q got %q", c.src, c.want, got)
		}
	}
}

func TestInclude(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "public", "header.html"),
		[]byte(`<h1>{$title}</h1>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "page.html"),
		[]byte(`{include file="public/header" /}<p>正文</p>`), 0o644); err != nil {
		t.Fatal(err)
	}

	e := thinktpl.New(dir)
	out, err := e.String("page", map[string]any{"title": "首页"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "<h1>首页</h1>") || !strings.Contains(out, "<p>正文</p>") {
		t.Fatalf("include 输出不符: %q", out)
	}
}

func TestLiteralAndComment(t *testing.T) {
	src := `{literal}{$不改}{/literal}{// 这是注释}{/* 块注释 */}结束`
	got := render(t, src, map[string]any{})
	if got != `{$不改}结束` {
		t.Fatalf("literal/注释处理不符: %q", got)
	}
}

// 默认转义：变量里的 HTML 不应被当作标签执行。
func TestAutoEscape(t *testing.T) {
	got := render(t, `{$x}`, map[string]any{"x": `<script>alert(1)</script>`})
	if strings.Contains(got, "<script>") {
		t.Fatalf("未转义: %q", got)
	}
	if !strings.Contains(got, "&lt;script&gt;") {
		t.Fatalf("转义结果不符: %q", got)
	}

	// 显式 raw 才原样输出
	got = render(t, `{$x|raw}`, map[string]any{"x": `<b>粗</b>`})
	if !strings.Contains(got, "<b>粗</b>") {
		t.Fatalf("raw 未生效: %q", got)
	}
}

func TestCompileErrors(t *testing.T) {
	bad := []string{
		`{volist name="list" id="vo"}没有闭合`,
		`{if condition="$a gt 1"}没闭合`,
		`{/volist}`,
		`{if condition="$a gt"}表达式不完整`,
	}

	for _, src := range bad {
		if _, err := thinktpl.Compile(src); err == nil {
			t.Fatalf("应编译失败: %s", src)
		}
	}
}

// CSS/JS 里的大括号必须原样输出，不能被当成模板标签。
func TestCSSNotParsedAsTag(t *testing.T) {
	src := `<style>body { font: 15px/1.7 sans-serif; }</style>`
	got := render(t, src, nil)
	if got != src {
		t.Fatalf("CSS 被误解析: %q", got)
	}
}

func TestEngineReload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.html")
	if err := os.WriteFile(path, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}

	e := thinktpl.New(dir)
	e.SetDev(true) // 每次渲染重新编译

	out, err := e.String("a", nil)
	if err != nil || out != "v1" {
		t.Fatalf("首次渲染: %q %v", out, err)
	}

	if err := os.WriteFile(path, []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err = e.String("a", nil)
	if err != nil || out != "v2" {
		t.Fatalf("dev 模式应自动重载: %q %v", out, err)
	}
}

// 模板名必须留在 root 内：../ 与绝对路径都要被拒绝，且绝不能读到 root 外的文件。
func TestTemplateNameEscapeRejected(t *testing.T) {
	parent := t.TempDir()
	secret := filepath.Join(parent, "secret.html")
	if err := os.WriteFile(secret, []byte("TOP-SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(parent, "views")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	e := thinktpl.New(root)
	for _, name := range []string{"../secret", "a/../../secret", secret} {
		out, err := e.String(name, nil)
		if err == nil {
			t.Fatalf("%q 应被拒绝，实际渲染出 %q", name, out)
		}
		if strings.Contains(out, "TOP-SECRET") {
			t.Fatalf("%q 读到了 root 外的文件", name)
		}
	}

	// 正常模板不受影响
	if out, err := e.String("index", nil); err != nil || !strings.Contains(out, "ok") {
		t.Fatalf("正常模板应可渲染: %q %v", out, err)
	}
}

// ── T7 回归：volist 的变量 offset/length 与变量 empty ───────────────

// VOL-1 回归：offset/length 传变量此前生成 `get . "o"` 裸表达式——
// get 被当成零参函数，编译通过但渲染必然失败。修复后必须可正常渲染。
func TestVolistVarOffsetLength(t *testing.T) {
	src := `{volist name="list" id="vo" offset="$o" length="$n"}{$vo};{/volist}`
	data := map[string]any{
		"o":    1,
		"n":    2,
		"list": []any{"a", "b", "c", "d"},
	}

	got := render(t, src, data)
	if got != "b;c;" {
		t.Fatalf("变量 offset/length 渲染不符: %q", got)
	}
}

// EMPTY-1 回归：empty 属性支持变量（对齐 TP 的 empty="$msg"）。
func TestVolistEmptyVar(t *testing.T) {
	src := `{volist name="list" id="vo" empty="$msg"}x{/volist}`
	if got := render(t, src, map[string]any{"list": []any{}, "msg": "暂无数据"}); got != "暂无数据" {
		t.Fatalf("empty 变量渲染不符: %q", got)
	}

	// 字面量路径保持不变
	src2 := `{volist name="list" id="vo" empty="暂无"}x{/volist}`
	if got := render(t, src2, map[string]any{"list": []any{}}); got != "暂无" {
		t.Fatalf("empty 字面量渲染不符: %q", got)
	}

	// 非空列表不触发 empty
	src3 := `{volist name="list" id="vo" empty="$msg"}{$vo}{/volist}`
	if got := render(t, src3, map[string]any{"list": []any{"有"}, "msg": "暂无数据"}); got != "有" {
		t.Fatalf("非空列表不应触发 empty: %q", got)
	}
}
