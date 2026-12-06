package thinktpl_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/view/thinktpl"
)

// ── 测试用标签库 ──────────────────────────────────────────────────────

// demoLib 覆盖三类典型形态：
//
//	badge 自闭合：用 VarExpr 把属性变量编译进输出
//	panel 闭合：用 CompileBody 编译内部源码，包一层壳
//	each   闭合：CompileBody 带 binds，内部 {$u.x} 按循环变量解析
type demoLib struct{}

func (demoLib) Name() string { return "demo" }

func (demoLib) Tags() map[string]thinktpl.Tag {
	return map[string]thinktpl.Tag{
		"badge": {
			Attrs: []string{"text"},
			Handler: func(r *thinktpl.Runner, attrs map[string]string, _ string) (string, error) {
				return `<span class="badge">{{` + r.VarExpr(attrs["text"]) + `}}</span>`, nil
			},
		},
		"panel": {
			Attrs: []string{"title"},
			Close: true,
			Handler: func(r *thinktpl.Runner, attrs map[string]string, body string) (string, error) {
				inner, err := r.CompileBody(body, nil)
				if err != nil {
					return "", err
				}
				return `<div class="panel"><h2>` + attrs["title"] + `</h2>` + inner + `</div>`, nil
			},
		},
		"each": {
			Attrs: []string{"name", "id"},
			Close: true,
			Handler: func(r *thinktpl.Runner, attrs map[string]string, body string) (string, error) {
				id := attrs["id"]
				if id == "" {
					id = "item"
				}
				inner, err := r.CompileBody(body, map[string]string{id: "$" + id})
				if err != nil {
					return "", err
				}
				return `{{range $` + id + ` := ` + r.VarExpr(attrs["name"]) + `}}` + inner + `{{end}}`, nil
			},
		},
	}
}

// renderLib 用临时目录 + 注册标签库渲染单模板。
func renderLib(t *testing.T, tpl string, data map[string]any, libs ...thinktpl.TagLib) string {
	t.Helper()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(tpl), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := thinktpl.New(dir, thinktpl.WithTagLib(libs...)).String("index", data)
	if err != nil {
		t.Fatalf("渲染失败: %v（模板: %s）", err, tpl)
	}
	return out
}

// compileLib 直接走编译层，断言错误信息（错误路径不经过渲染）。
func compileLib(t *testing.T, tpl string, libs ...thinktpl.TagLib) error {
	t.Helper()
	_, err := thinktpl.Compile(tpl, libs...)
	return err
}

// ── 自闭合标签 ────────────────────────────────────────────────────────

func TestLibSelfClosing(t *testing.T) {
	tpl := `Hello {badge text="$name"}`

	got := renderLib(t, tpl, map[string]any{"name": "tom"}, demoLib{})
	want := `Hello <span class="badge">tom</span>`
	if got != want {
		t.Fatalf("自闭合标签输出不符\n 得到 %q\n 期望 %q", got, want)
	}
}

// 输出仍走 html/template 转义——自定义标签不绕过安全模型。
func TestLibSelfClosingEscaped(t *testing.T) {
	tpl := `{badge text="$name"}`

	got := renderLib(t, tpl, map[string]any{"name": `<b>x</b>`}, demoLib{})
	if !strings.Contains(got, "&lt;b&gt;") {
		t.Fatalf("内容应被转义，实际 %q", got)
	}
}

// 循环体内引用循环变量：VarExpr 要遵循外层作用域。
func TestLibInsideVolist(t *testing.T) {
	tpl := `{volist name="$items" id="vo"}{badge text="$vo.tag"}{/volist}`
	data := map[string]any{
		"items": []map[string]any{{"tag": "a"}, {"tag": "b"}},
	}

	got := renderLib(t, tpl, data, demoLib{})
	want := `<span class="badge">a</span><span class="badge">b</span>`
	if got != want {
		t.Fatalf("循环内标签输出不符\n 得到 %q\n 期望 %q", got, want)
	}
}

// ── 闭合标签 ─────────────────────────────────────────────────────────

func TestLibClosedPanel(t *testing.T) {
	tpl := `{panel title="关于"}正文 {$x}{/panel}`
	data := map[string]any{"x": "内容"}

	got := renderLib(t, tpl, data, demoLib{})
	want := `<div class="panel"><h2>关于</h2>正文 内容</div>`
	if got != want {
		t.Fatalf("闭合标签输出不符\n 得到 %q\n 期望 %q", got, want)
	}
}

// 同名闭合标签嵌套：截块要按深度配对，不能被内层 {/panel} 提前截断。
func TestLibClosedNested(t *testing.T) {
	tpl := `{panel title="a"}{panel title="b"}in{/panel}{/panel}`

	got := renderLib(t, tpl, nil, demoLib{})
	want := `<div class="panel"><h2>a</h2><div class="panel"><h2>b</h2>in</div></div>`
	if got != want {
		t.Fatalf("嵌套输出不符\n 得到 %q\n 期望 %q", got, want)
	}
}

// binds：标签声明的变量在内部源码里按循环变量解析。
func TestLibClosedWithBinds(t *testing.T) {
	tpl := `{each name="$users" id="u"}{$u.name},{/each}`
	data := map[string]any{
		"users": []map[string]any{{"name": "alice"}, {"name": "bob"}},
	}

	got := renderLib(t, tpl, data, demoLib{})
	want := `alice,bob,`
	if got != want {
		t.Fatalf("binds 输出不符\n 得到 %q\n 期望 %q", got, want)
	}
}

// 默认迭代变量名 item。
func TestLibClosedBindsDefault(t *testing.T) {
	tpl := `{each name="$nums"}{$item},{/each}`
	data := map[string]any{"nums": []int{1, 2}}

	got := renderLib(t, tpl, data, demoLib{})
	if got != "1,2," {
		t.Fatalf("默认变量名输出不符，实际 %q", got)
	}
}

// {switch} 分支里的自定义标签：compileInner 也要带上标签库。
func TestLibInsideSwitch(t *testing.T) {
	tpl := `{switch name="level"}` +
		`{case value="1"}{badge text="$level"}{/case}` +
		`{default}none{/switch}`

	got := renderLib(t, tpl, map[string]any{"level": 1}, demoLib{})
	want := `<span class="badge">1</span>`
	if got != want {
		t.Fatalf("switch 内标签输出不符\n 得到 %q\n 期望 %q", got, want)
	}
}

// ── 未注册与转义语义 ─────────────────────────────────────────────────

// 注册了标签库之后，未注册的名字仍然原样输出（CSS/JS 大括号不受影响）。
func TestLibUnknownStaysLiteral(t *testing.T) {
	tpl := `a {widget x="1"} b { width: 10px }`

	got := renderLib(t, tpl, nil, demoLib{})
	if got != tpl {
		t.Fatalf("未知标签应原样输出\n 得到 %q\n 期望 %q", got, tpl)
	}
}

// ── 错误路径 ─────────────────────────────────────────────────────────

func TestLibAttrRejected(t *testing.T) {
	err := compileLib(t, `{badge text="$x" color="red"}`, demoLib{})
	if err == nil || !strings.Contains(err.Error(), "不支持属性") {
		t.Fatalf("白名单外的属性应报错，实际 %v", err)
	}
}

func TestLibClosedMissingEnd(t *testing.T) {
	err := compileLib(t, `{panel title="x"}body`, demoLib{})
	if err == nil || !strings.Contains(err.Error(), "{/panel}") {
		t.Fatalf("缺闭合应报错，实际 %v", err)
	}
}

func TestLibClosedSelfClosingForm(t *testing.T) {
	err := compileLib(t, `{panel title="x" /}`, demoLib{})
	if err == nil || !strings.Contains(err.Error(), "闭合标签") {
		t.Fatalf("闭合标签写成自闭合应报错，实际 %v", err)
	}
}

func TestLibStrayEnd(t *testing.T) {
	err := compileLib(t, `{/panel}`, demoLib{})
	if err == nil || !strings.Contains(err.Error(), "多余的结束标签") {
		t.Fatalf("多余闭合应报错，实际 %v", err)
	}
}

// ── 注册期校验 ────────────────────────────────────────────────────────

type badLib struct {
	kind string
}

func (badLib) Name() string { return "bad" }

func (l badLib) Tags() map[string]thinktpl.Tag {
	switch l.kind {
	case "builtin":
		return map[string]thinktpl.Tag{
			"if": {Handler: func(*thinktpl.Runner, map[string]string, string) (string, error) { return "", nil }},
		}
	case "nohandler":
		return map[string]thinktpl.Tag{"x": {}}
	case "emptyname":
		return map[string]thinktpl.Tag{"  ": {Handler: func(*thinktpl.Runner, map[string]string, string) (string, error) { return "", nil }}}
	}
	return nil
}

func TestLibCollisionWithBuiltin(t *testing.T) {
	err := compileLib(t, "x", badLib{kind: "builtin"})
	if err == nil || !strings.Contains(err.Error(), "重名") {
		t.Fatalf("与内置标签重名应报错，实际 %v", err)
	}
}

func TestLibMissingHandler(t *testing.T) {
	err := compileLib(t, "x", badLib{kind: "nohandler"})
	if err == nil || !strings.Contains(err.Error(), "Handler") {
		t.Fatalf("缺 Handler 应报错，实际 %v", err)
	}
}

func TestLibEmptyTagName(t *testing.T) {
	err := compileLib(t, "x", badLib{kind: "emptyname"})
	if err == nil || !strings.Contains(err.Error(), "空标签名") {
		t.Fatalf("空标签名应报错，实际 %v", err)
	}
}

// 同一标签被两个库声明。
func TestLibDuplicateAcrossLibs(t *testing.T) {
	err := compileLib(t, "x", demoLib{}, demoLib{})
	if err == nil || !strings.Contains(err.Error(), "多个标签库") {
		t.Fatalf("跨库重名应报错，实际 %v", err)
	}
}

// 空标签库。
type emptyLib struct{}

func (emptyLib) Name() string                  { return "empty" }
func (emptyLib) Tags() map[string]thinktpl.Tag { return map[string]thinktpl.Tag{} }

func TestLibNoTags(t *testing.T) {
	err := compileLib(t, "x", emptyLib{})
	if err == nil || !strings.Contains(err.Error(), "未声明任何标签") {
		t.Fatalf("空标签库应报错，实际 %v", err)
	}
}

// ── App 选项接线 ─────────────────────────────────────────────────────

func TestLibEngineOption(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(`{badge text="$v"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	e := thinktpl.New(dir, thinktpl.WithTagLib(demoLib{}))
	got, err := e.String("index", map[string]any{"v": "ok"})
	if err != nil {
		t.Fatal(err)
	}
	if got != `<span class="badge">ok</span>` {
		t.Fatalf("WithTagLib 未生效，实际 %q", got)
	}
}
