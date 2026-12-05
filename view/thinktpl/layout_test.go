package thinktpl_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/view/thinktpl"
)

// writeTpl 在目录里写一个模板文件（自动建子目录）。
func writeTpl(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestExtendBasic(t *testing.T) {
	dir := t.TempDir()
	writeTpl(t, dir, "layout.html", `<html><head><title>{block name="title"}默认标题{/block}</title></head>
<body>{block name="content"}默认内容{/block}</body></html>`)

	writeTpl(t, dir, "page.html", `{extend name="layout" /}
{block name="title"}页面标题{/block}
{block name="content"}<p>正文</p>{/block}`)

	e := thinktpl.New(dir)
	out, err := e.String("page", nil)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(out, "<title>页面标题</title>") {
		t.Fatalf("title 未覆盖: %s", out)
	}
	if !strings.Contains(out, "<p>正文</p>") {
		t.Fatalf("content 未覆盖: %s", out)
	}
	if strings.Contains(out, "默认") {
		t.Fatalf("默认内容应被替换: %s", out)
	}
}

// 没有覆盖的 block 保留父模板默认内容。
func TestExtendKeepsDefaults(t *testing.T) {
	dir := t.TempDir()
	writeTpl(t, dir, "layout.html", `[{block name="a"}A默认{/block}][{block name="b"}B默认{/block}]`)
	writeTpl(t, dir, "page.html", `{extend name="layout" /}{block name="a"}A新{/block}`)

	e := thinktpl.New(dir)
	out, err := e.String("page", nil)
	if err != nil {
		t.Fatal(err)
	}
	if out != "[A新][B默认]" {
		t.Fatalf("默认内容处理不符: %q", out)
	}
}

// 多层继承：page → middle → base。
func TestExtendMultiLevel(t *testing.T) {
	dir := t.TempDir()
	writeTpl(t, dir, "base.html", `<body>{block name="main"}base{/block}</body>`)
	writeTpl(t, dir, "middle.html", `{extend name="base" /}{block name="main"}<div>{block name="inner"}middle{/block}</div>{/block}`)
	writeTpl(t, dir, "page.html", `{extend name="middle" /}{block name="inner"}page{/block}`)

	e := thinktpl.New(dir)
	out, err := e.String("page", nil)
	if err != nil {
		t.Fatal(err)
	}
	if out != "<body><div>page</div></body>" {
		t.Fatalf("多层继承不符: %q", out)
	}
}

// 子模板的 block 里可以使用变量、循环与条件。
func TestExtendWithLogic(t *testing.T) {
	dir := t.TempDir()
	writeTpl(t, dir, "layout.html", `{block name="content"}空{/block}`)
	writeTpl(t, dir, "page.html", `{extend name="layout" /}{block name="content"}
<h1>{$title}</h1>
{volist name="list" id="vo"}<li>{$vo}</li>{/volist}
{if condition="$n gt 1"}多{else/}少{/if}
{/block}`)

	e := thinktpl.New(dir)
	out, err := e.String("page", map[string]any{
		"title": "标题",
		"list":  []string{"a", "b"},
		"n":     2,
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"<h1>标题</h1>", "<li>a</li>", "<li>b</li>", "多"} {
		if !strings.Contains(out, want) {
			t.Fatalf("缺少 %q:\n%s", want, out)
		}
	}
}

// 父模板里的 include 仍然可用。
func TestExtendWithInclude(t *testing.T) {
	dir := t.TempDir()
	writeTpl(t, dir, "public/header.html", `<header>{$site}</header>`)
	writeTpl(t, dir, "layout.html", `{include file="public/header" /}{block name="content"}{/block}`)
	writeTpl(t, dir, "page.html", `{extend name="layout" /}{block name="content"}正文{/block}`)

	e := thinktpl.New(dir)
	out, err := e.String("page", map[string]any{"site": "站点"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "<header>站点</header>") || !strings.Contains(out, "正文") {
		t.Fatalf("include + extend 组合不符: %s", out)
	}
}

// 父模板不存在时报错，而不是静默渲染空页面。
func TestExtendMissingLayout(t *testing.T) {
	dir := t.TempDir()
	writeTpl(t, dir, "page.html", `{extend name="nope" /}`)

	e := thinktpl.New(dir)
	if _, err := e.String("page", nil); err == nil {
		t.Fatal("父模板缺失应报错")
	}
}

// 循环继承必须被阻断。
func TestExtendCycle(t *testing.T) {
	dir := t.TempDir()
	writeTpl(t, dir, "a.html", `{extend name="b" /}`)
	writeTpl(t, dir, "b.html", `{extend name="a" /}`)

	e := thinktpl.New(dir)
	_, err := e.String("a", nil)
	if err == nil {
		t.Fatal("循环继承应报错")
	}
	if !strings.Contains(err.Error(), "循环") {
		t.Fatalf("错误信息应说明循环继承: %v", err)
	}
}

// 自闭合 block 视为空内容。
func TestBlockSelfClose(t *testing.T) {
	dir := t.TempDir()
	writeTpl(t, dir, "layout.html", `[{block name="a" /}]`)
	writeTpl(t, dir, "page.html", `{extend name="layout" /}{block name="a"}X{/block}`)

	e := thinktpl.New(dir)
	out, err := e.String("page", nil)
	if err != nil {
		t.Fatal(err)
	}
	if out != "[X]" {
		t.Fatalf("自闭合 block 处理不符: %q", out)
	}
}
