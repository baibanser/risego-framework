package thinktpl_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/view/thinktpl"
)

// compile 只编译不渲染，用于断言错误。
func compileErr(t *testing.T, src string) error {
	t.Helper()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := thinktpl.New(dir).String("index", nil)
	return err
}

func TestSwitchBasic(t *testing.T) {
	src := `{switch name="level"}{case value="1"}VIP{/case}{case value="2"}普通{/case}{default /}未知{/switch}`

	cases := map[string]string{
		"1":   "VIP",
		"2":   "普通",
		"9":   "未知",
		"":    "未知",
		"abc": "未知",
	}

	for in, want := range cases {
		if got := render(t, src, map[string]any{"level": in}); got != want {
			t.Errorf("level=%q → %q，期望 %q", in, got, want)
		}
	}
}

// 数字与字符串要能宽松匹配：{case value="1"} 应命中 int 1。
func TestSwitchLooseCompare(t *testing.T) {
	src := `{switch name="status"}{case value="1"}启用{/case}{default /}停用{/switch}`

	if got := render(t, src, map[string]any{"status": 1}); got != "启用" {
		t.Fatalf("int 1 未命中: %q", got)
	}
	if got := render(t, src, map[string]any{"status": 0}); got != "停用" {
		t.Fatalf("int 0 应落到 default: %q", got)
	}
}

func TestSwitchWithoutDefault(t *testing.T) {
	src := `[{switch name="x"}{case value="a"}A{/case}{case value="b"}B{/case}{/switch}]`

	if got := render(t, src, map[string]any{"x": "a"}); got != "[A]" {
		t.Fatalf("命中 case 不符: %q", got)
	}
	// 无 default 且不命中 → 什么都不输出（TP 行为）
	if got := render(t, src, map[string]any{"x": "z"}); got != "[]" {
		t.Fatalf("未命中应为空: %q", got)
	}
}

func TestSwitchOnlyDefault(t *testing.T) {
	src := `{switch name="x"}{default /}兜底{/switch}`
	if got := render(t, src, map[string]any{"x": "whatever"}); got != "兜底" {
		t.Fatalf("只有 default 时应无条件输出: %q", got)
	}
}

func TestSwitchEmptyCase(t *testing.T) {
	src := `[{switch name="x"}{case value="1" /}{case value="2"}two{/case}{/switch}]`
	if got := render(t, src, map[string]any{"x": "1"}); got != "[]" {
		t.Fatalf("自闭合 case 应为空: %q", got)
	}
	if got := render(t, src, map[string]any{"x": "2"}); got != "[two]" {
		t.Fatalf("后续 case 不应受影响: %q", got)
	}
}

// case 里可以嵌套其他标签（if / volist），且作用域不泄漏。
func TestSwitchNestedTags(t *testing.T) {
	src := `{switch name="kind"}
{case value="list"}
{volist name="items" id="it"}{$i}:{$it};{/volist}
{/case}
{case value="one"}
{if condition="$n gt 0"}有{else/}无{/if}
{/case}
{/switch}`

	out := render(t, src, map[string]any{
		"kind":  "list",
		"items": []string{"a", "b"},
	})
	if !strings.Contains(out, "1:a;2:b;") {
		t.Fatalf("case 内 volist 不符: %q", out)
	}

	out = render(t, src, map[string]any{"kind": "one", "n": 3})
	if !strings.Contains(out, "有") {
		t.Fatalf("case 内 if 不符: %q", out)
	}
}

// 循环变量不该从 case 泄漏到兄弟分支或 switch 之后。
func TestSwitchScopeIsolation(t *testing.T) {
	src := `{switch name="k"}
{case value="a"}{volist name="list" id="vo"}{$vo}{/volist}{/case}
{case value="b"}{$vo}{/case}
{/switch}`

	// k=b 时，vo 未定义 → 取不到值，输出空
	out := render(t, src, map[string]any{"k": "b", "list": []string{"x"}})
	if strings.Contains(out, "x") {
		t.Fatalf("循环变量泄漏到了兄弟分支: %q", out)
	}
}

// switch 支持嵌套。
func TestSwitchNested(t *testing.T) {
	src := `{switch name="a"}{case value="1"}{switch name="b"}{case value="x"}1x{/case}{default /}1?{/switch}{/case}{default /}?{/switch}`

	if got := render(t, src, map[string]any{"a": "1", "b": "x"}); got != "1x" {
		t.Fatalf("嵌套 switch 内层未命中: %q", got)
	}
	if got := render(t, src, map[string]any{"a": "1", "b": "y"}); got != "1?" {
		t.Fatalf("嵌套 switch 内层 default 不符: %q", got)
	}
	if got := render(t, src, map[string]any{"a": "2", "b": "x"}); got != "?" {
		t.Fatalf("嵌套 switch 外层 default 不符: %q", got)
	}
}

func TestSwitchErrors(t *testing.T) {
	cases := map[string]string{
		"缺 name":    `{switch}{case value="1"}x{/case}{/switch}`,
		"缺 /switch": `{switch name="x"}{case value="1"}x{/case}`,
		"缺 /case":   `{switch name="x"}{case value="1"}x{/switch}`,
	}

	for name, src := range cases {
		if err := compileErr(t, src); err == nil {
			t.Errorf("%s：应该报错", name)
		}
	}
}

func TestForBasic(t *testing.T) {
	src := `{for start="1" end="4" name="i"}{$i}{/for}`
	if got := render(t, src, nil); got != "123" {
		t.Fatalf("for 基本用法不符: %q", got)
	}
}

func TestForStep(t *testing.T) {
	src := `{for start="0" end="10" step="3" name="i"}{$i},{/for}`
	if got := render(t, src, nil); got != "0,3,6,9," {
		t.Fatalf("for step 不符: %q", got)
	}
}

func TestForDescending(t *testing.T) {
	src := `{for start="3" end="0" step="-1" name="i"}{$i}{/for}`
	if got := render(t, src, nil); got != "321" {
		t.Fatalf("倒序 for 不符: %q", got)
	}
}

// comparison="elt" 表示包含末尾（<=）。
func TestForInclusive(t *testing.T) {
	src := `{for start="1" end="3" comparison="elt" name="i"}{$i}{/for}`
	if got := render(t, src, nil); got != "123" {
		t.Fatalf("elt 应包含末尾: %q", got)
	}
}

// start / end 可以来自变量。
func TestForWithVariables(t *testing.T) {
	src := `{for start="$from" end="$to" name="i"}{$i}{/for}`
	if got := render(t, src, map[string]any{"from": 2, "to": 5}); got != "234" {
		t.Fatalf("变量作为边界不符: %q", got)
	}
}

// 默认变量名是 i。
func TestForDefaultName(t *testing.T) {
	src := `{for start="0" end="2"}{$i}{/for}`
	if got := render(t, src, nil); got != "01" {
		t.Fatalf("默认变量名不符: %q", got)
	}
}

func TestForErrors(t *testing.T) {
	cases := map[string]string{
		"缺 /for":        `{for start="1" end="3" name="i"}x`,
		"未知 comparison": `{for start="1" end="3" comparison="xx" name="i"}x{/for}`,
	}

	for name, src := range cases {
		if err := compileErr(t, src); err == nil {
			t.Errorf("%s：应该报错", name)
		}
	}
}

// 迭代次数有上限，写错 end 不会把进程拖死。
func TestForIterationCap(t *testing.T) {
	src := `{for start="0" end="100000000" name="i"}{$i}{/for}`
	got := render(t, src, nil)

	if strings.Count(got, "") < 1000 {
		t.Fatal("输出长度异常")
	}
	// 10000 个数字 + 分隔，不应无限增长
	if len(got) > 60000 {
		t.Fatalf("迭代未被限制，输出长度 %d", len(got))
	}
}
