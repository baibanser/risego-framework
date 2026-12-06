package thinktpl_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/view/thinktpl"
)

// renderTag 用临时目录渲染单模板（与 thinktpl_test.go 的 render 同构，
// 但那份在同一个包里，这里换个名字避免重名）。
func renderTag(t *testing.T, tpl string, data map[string]any) string {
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

// ── in / notin ────────────────────────────────────────────────────────

func TestTagIn(t *testing.T) {
	tpl := `{in name="status" value="1,2,3"}YES{/in}`

	if got := renderTag(t, tpl, map[string]any{"status": 1}); got != "YES" {
		t.Fatalf("int 1 应命中，实际 %q", got)
	}
	if got := renderTag(t, tpl, map[string]any{"status": "2"}); got != "YES" {
		t.Fatalf("string \"2\" 应命中，实际 %q", got)
	}
	if got := renderTag(t, tpl, map[string]any{"status": 9}); got != "" {
		t.Fatalf("9 不应命中，实际 %q", got)
	}
}

// value 是变量时，按切片匹配。
func TestTagInSliceValue(t *testing.T) {
	tpl := `{in name="status" value="$allowed"}YES{/in}`
	data := map[string]any{"status": "b", "allowed": []string{"a", "b"}}

	if got := renderTag(t, tpl, data); got != "YES" {
		t.Fatalf("应命中切片，实际 %q", got)
	}
}

func TestTagNotIn(t *testing.T) {
	tpl := `{notin name="status" value="1,2"}OTHER{/notin}`

	if got := renderTag(t, tpl, map[string]any{"status": 5}); got != "OTHER" {
		t.Fatalf("5 应命中 notin，实际 %q", got)
	}
	if got := renderTag(t, tpl, map[string]any{"status": 1}); got != "" {
		t.Fatalf("1 不应命中 notin，实际 %q", got)
	}
}

// ── between / notbetween ──────────────────────────────────────────────

func TestTagBetween(t *testing.T) {
	tpl := `{between name="age" value="18,60"}ADULT{/between}`

	cases := []struct {
		age  any
		want string
	}{
		{18, "ADULT"}, // 闭区间含端点
		{60, "ADULT"},
		{30, "ADULT"},
		{"25", "ADULT"}, // 字符串数值也支持
		{17, ""},
		{61, ""},
	}
	for _, c := range cases {
		if got := renderTag(t, tpl, map[string]any{"age": c.age}); got != c.want {
			t.Fatalf("age=%v 期望 %q，实际 %q", c.age, c.want, got)
		}
	}
}

func TestTagNotBetween(t *testing.T) {
	tpl := `{notbetween name="age" value="18,60"}MINOR-OR-SENIOR{/notbetween}`

	if got := renderTag(t, tpl, map[string]any{"age": 10}); got != "MINOR-OR-SENIOR" {
		t.Fatalf("10 应在区间外，实际 %q", got)
	}
	if got := renderTag(t, tpl, map[string]any{"age": 30}); got != "" {
		t.Fatalf("30 应在区间内，实际 %q", got)
	}
}

// 非数值时判定为 false（不猜结果）。
func TestTagBetweenNonNumeric(t *testing.T) {
	tpl := `{between name="v" value="1,10"}IN{/between}`

	if got := renderTag(t, tpl, map[string]any{"v": "abc"}); got != "" {
		t.Fatalf("非数值不应命中，实际 %q", got)
	}
	if got := renderTag(t, tpl, map[string]any{"v": nil}); got != "" {
		t.Fatalf("nil 不应命中，实际 %q", got)
	}
}

// 区间写成一段要报错，不能静默当 0。
func TestTagBetweenBadValue(t *testing.T) {
	errMsg := compileErr(t, `{between name="age" value="18"}X{/between}`).Error()
	if !strings.Contains(errMsg, "两个值") {
		t.Fatalf("错误信息应说明需要两个值: %s", errMsg)
	}
}

// ── present / notpresent ──────────────────────────────────────────────

func TestTagPresent(t *testing.T) {
	tpl := `{present name="name"}HAS{/present}`

	cases := []struct {
		v    any
		want string
	}{
		{"tom", "HAS"},
		{"", ""},
		{nil, ""},
	}
	for _, c := range cases {
		if got := renderTag(t, tpl, map[string]any{"name": c.v}); got != c.want {
			t.Fatalf("name=%v 期望 %q，实际 %q", c.v, c.want, got)
		}
	}
}

// present 对 0 判定为「有」（0 不是空串）。
func TestTagPresentZero(t *testing.T) {
	tpl := `{present name="n"}HAS{/present}`
	if got := renderTag(t, tpl, map[string]any{"n": 0}); got != "HAS" {
		t.Fatalf("0 应算 present，实际 %q", got)
	}
}

// ── defined / notdefined ──────────────────────────────────────────────

func TestTagDefined(t *testing.T) {
	tpl := `{defined name="v"}DEF{/defined}`

	// 用切片而不是 map[any]string：nil 不能作为 map 键，
	// 且 []int{} 不可比较
	cases := []struct {
		v    any
		want string
	}{
		{"x", "DEF"},
		{"", "DEF"}, // 空串也算有值
		{0, "DEF"},
		{nil, ""},
		{[]int{}, "DEF"},
	}
	for _, c := range cases {
		if got := renderTag(t, tpl, map[string]any{"v": c.v}); got != c.want {
			t.Fatalf("v=%v 期望 %q，实际 %q", c.v, c.want, got)
		}
	}
}

// defined 与 empty 的语义差异要明确：空切片是 defined 但 empty。
func TestTagDefinedVsEmpty(t *testing.T) {
	definedTpl := `{defined name="list"}D{/defined}`
	emptyTpl := `{empty name="list"}E{/empty}`

	data := map[string]any{"list": []string{}}
	if got := renderTag(t, definedTpl, data); got != "D" {
		t.Fatalf("空切片应算 defined，实际 %q", got)
	}
	if got := renderTag(t, emptyTpl, data); got != "E" {
		t.Fatalf("空切片应算 empty，实际 %q", got)
	}
}

func TestTagNotDefined(t *testing.T) {
	tpl := `{notdefined name="v"}MISSING{/notdefined}`

	if got := renderTag(t, tpl, map[string]any{"v": nil}); got != "MISSING" {
		t.Fatalf("nil 应未定义，实际 %q", got)
	}
	if got := renderTag(t, tpl, map[string]any{"v": "x"}); got != "" {
		t.Fatalf("有值不应命中，实际 %q", got)
	}
}

// ── heq / nheq ────────────────────────────────────────────────────────

// heq 严格比较：1 与 "1" 不相等（eq 认为相等）。
func TestTagHeq(t *testing.T) {
	heqTpl := `{heq name="v" value="1"}SAME{/heq}`
	eqTpl := `{eq name="v" value="1"}SAME{/eq}`

	data := map[string]any{"v": "1"}
	if got := render(t, heqTpl, data); got != "" {
		t.Fatalf(`heq 对 "1" 与 1 应不相等，实际 %q`, got)
	}
	if got := render(t, eqTpl, data); got != "SAME" {
		t.Fatalf(`eq 对 "1" 与 1 应相等，实际 %q`, got)
	}

	// 同类型时 heq 命中
	if got := renderTag(t, `{heq name="v" value="x"}SAME{/heq}`, map[string]any{"v": "x"}); got != "SAME" {
		t.Fatalf("同类型值应相等，实际 %q", got)
	}
}

func TestTagNheq(t *testing.T) {
	tpl := `{nheq name="v" value="x"}DIFF{/nheq}`

	if got := renderTag(t, tpl, map[string]any{"v": "y"}); got != "DIFF" {
		t.Fatalf("不同值应命中，实际 %q", got)
	}
	if got := renderTag(t, tpl, map[string]any{"v": "x"}); got != "" {
		t.Fatalf("相同值不应命中，实际 %q", got)
	}
}

// ── 嵌套与组合 ────────────────────────────────────────────────────────

// 新标签可与 if、volist 嵌套。
func TestNewTagsNested(t *testing.T) {
	tpl := `{volist name="list" id="it"}{in name="it.status" value="1,2"}[{$it.name}]{/in}{/volist}`
	data := map[string]any{
		"list": []map[string]any{
			{"name": "a", "status": 1},
			{"name": "b", "status": 9},
			{"name": "c", "status": 2},
		},
	}

	got := renderTag(t, tpl, data)
	if got != "[a][c]" {
		t.Fatalf("嵌套结果错误: %q", got)
	}
}

// 两个新标签互相嵌套。
func TestNewTagsNestedEachOther(t *testing.T) {
	tpl := `{present name="u"}{between name="age" value="18,60"}OK{/between}{/present}`

	if got := renderTag(t, tpl, map[string]any{"u": "x", "age": 30}); got != "OK" {
		t.Fatalf("嵌套应输出 OK，实际 %q", got)
	}
	if got := renderTag(t, tpl, map[string]any{"u": "", "age": 30}); got != "" {
		t.Fatalf("present 不满足时应整体不输出，实际 %q", got)
	}
}

// 缺少必填属性要报错。
func TestNewTagsMissingAttr(t *testing.T) {
	for _, tpl := range []string{
		`{in name="x"}Y{/in}`,
		`{in value="1"}Y{/in}`,
		`{between name="x"}Y{/between}`,
		`{present}Y{/present}`,
		`{defined}Y{/defined}`,
	} {
		msg := compileErr(t, tpl).Error()
		if !strings.Contains(msg, "需要") && !strings.Contains(msg, "缺少") {
			t.Fatalf("模板 %s 的错误信息应说明缺属性，实际: %s", tpl, msg)
		}
	}
}

// 结束标签不匹配要报错。
func TestNewTagsMismatchedClose(t *testing.T) {
	compileErr(t, `{in name="x" value="1"}Y{/notin}`)
}
