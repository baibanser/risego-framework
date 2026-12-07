package thinktpl

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Engine 负责加载模板目录、编译并渲染。
//
// 模板名用相对路径去掉扩展名，例如 view/index/index.html → "index/index"。
// {include file="public/header"} 里的 file 也是这个名字。
type Engine struct {
	root    string
	exts    []string
	funcs   template.FuncMap
	taglibs []TagLib
	dev     bool

	mu   sync.RWMutex
	tmpl *template.Template
}

// Option 是引擎的可选项。
type Option func(*Engine)

// WithTagLib 注册自定义标签库（见 taglib.go）。
// 重名冲突在编译时统一报错，不在这里拦截（Option 无法返回错误）。
func WithTagLib(libs ...TagLib) Option {
	return func(e *Engine) { e.taglibs = append(e.taglibs, libs...) }
}

// WithExt 指定模板扩展名（默认 .html 与 .tpl）。
func WithExt(exts ...string) Option {
	return func(e *Engine) { e.exts = exts }
}

// WithFuncs 追加自定义函数。
func WithFuncs(m template.FuncMap) Option {
	return func(e *Engine) {
		for k, v := range m {
			e.funcs[k] = v
		}
	}
}

// New 创建引擎。
func New(root string, opts ...Option) *Engine {
	e := &Engine{
		root:  root,
		exts:  []string{".html", ".tpl"},
		funcs: FuncMap(),
	}
	for _, fn := range opts {
		fn(e)
	}
	return e
}

// SetDev 开启开发模式：每次渲染都重新编译，改模板不用重启。
func (e *Engine) SetDev(v bool) { e.dev = v }

// Reload 重新编译全部模板。
func (e *Engine) Reload() error {
	root := template.New("__root__").Funcs(e.funcs)
	names := map[string]bool{}

	err := filepath.WalkDir(e.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !e.match(path) {
			return nil
		}

		rel, err := filepath.Rel(e.root, path)
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(filepath.ToSlash(rel), filepath.Ext(rel))
		if names[name] {
			return fmt.Errorf("thinktpl: 模板名重复 %q（%s）", name, path)
		}
		names[name] = true

		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		// 先展开 {extend}/{block}，得到一份不含继承的完整模板
		expanded, err := compileWithExtend(string(raw), name, e.loadNamed, map[string]bool{})
		if err != nil {
			return fmt.Errorf("thinktpl: 展开 %s 失败: %w", rel, err)
		}

		compiled, err := Compile(expanded, e.taglibs...)
		if err != nil {
			return fmt.Errorf("thinktpl: 编译 %s 失败: %w", rel, err)
		}

		if _, err := root.New(name).Parse(compiled); err != nil {
			return fmt.Errorf("thinktpl: 解析 %s 失败: %w", rel, err)
		}
		return nil
	})
	if err != nil {
		return err
	}

	e.mu.Lock()
	e.tmpl = root
	e.mu.Unlock()
	return nil
}

// loadNamed 按模板名读取源码（自动尝试各扩展名）。
func (e *Engine) loadNamed(name string) (string, error) {
	name = strings.TrimSuffix(name, ".html")
	name = strings.TrimSuffix(name, ".tpl")

	// 模板名必须是相对 root 的路径。先 Clean 再判断，能同时挡住
	// "../secret" 与 "a/../../b" 两种写法，不必维护字符串黑名单。
	// 触发前提是模板名来自用户输入（例如按路由变量渲染指定模板）。
	rel := filepath.Clean(filepath.FromSlash(name))
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("thinktpl: 非法模板名 %q（必须是相对 root 的路径且不能越出）", name)
	}

	for _, ext := range e.exts {
		path := filepath.Join(e.root, rel+ext)
		if raw, err := os.ReadFile(path); err == nil {
			return string(raw), nil
		}
	}
	return "", fmt.Errorf("thinktpl: 找不到模板 %q", name)
}

func (e *Engine) match(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	for _, want := range e.exts {
		if ext == want {
			return true
		}
	}
	return false
}

// Render 渲染模板并返回可直接写入响应的 HTML。
func (e *Engine) Render(name string, data any) (template.HTML, error) {
	if e.dev {
		if err := e.Reload(); err != nil {
			return "", err
		}
	}

	e.mu.RLock()
	tmpl := e.tmpl
	e.mu.RUnlock()

	if tmpl == nil {
		if err := e.Reload(); err != nil {
			return "", err
		}
		e.mu.RLock()
		tmpl = e.tmpl
		e.mu.RUnlock()
	}

	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		return "", fmt.Errorf("thinktpl: 渲染 %s 失败: %w", name, err)
	}
	return template.HTML(buf.String()), nil //nolint:gosec // 模板产出的 HTML 本就该原样输出
}

// String 渲染为字符串（测试与调试用）。
func (e *Engine) String(name string, data any) (string, error) {
	out, err := e.Render(name, data)
	return string(out), err
}

// Names 返回已编译的模板名。
func (e *Engine) Names() []string {
	e.mu.RLock()
	defer e.mu.RUnlock()

	if e.tmpl == nil {
		return nil
	}

	var out []string
	for _, t := range e.tmpl.Templates() {
		if t.Name() == "__root__" {
			continue
		}
		out = append(out, t.Name())
	}
	sort.Strings(out)
	return out
}
