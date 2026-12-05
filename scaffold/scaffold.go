// Package scaffold 生成应用目录骨架（`rise new` 的实现）。
//
// 模板通过 go:embed 打进二进制，因此 `rise new` 不依赖任何外部文件：
// 一个可执行文件就能创建完整项目。
package scaffold

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

//go:embed all:skeleton
var files embed.FS

// Options 是创建应用骨架的参数。
type Options struct {
	// Module 是 Go module 路径，例如 demo 或 github.com/me/demo。
	Module string
	// Name 是应用名，默认取 Module 的最后一段。
	Name string
	// FrameworkPath 非空时写入 go.mod 的 replace，指向本地框架源码，
	// 便于框架尚未发版时直接联调。
	FrameworkPath string
}

// 模板占位符。
const (
	phModule    = "__MODULE__"
	phAppName   = "__APP_NAME__"
	phReplace   = "__REPLACE__"
	frameworkID = "github.com/baibanser/risego-framework"
)

// Create 在 dir 下生成应用骨架。dir 不存在则创建；已存在且非空则报错。
func Create(dir string, o Options) error {
	if o.Module == "" {
		return fmt.Errorf("scaffold: module path is required")
	}
	if o.Name == "" {
		o.Name = lastSegment(o.Module)
	}

	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		return fmt.Errorf("scaffold: directory %q is not empty", dir)
	}

	replaceLine := ""
	if o.FrameworkPath != "" {
		abs, err := filepath.Abs(o.FrameworkPath)
		if err != nil {
			return err
		}
		replaceLine = "replace " + frameworkID + " => " + filepath.ToSlash(abs)
	}

	return fs.WalkDir(files, "skeleton", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}

		rel := strings.TrimPrefix(path, "skeleton/")
		destRel := strings.TrimSuffix(rel, ".tmpl")
		dest := filepath.Join(dir, filepath.FromSlash(destRel))

		raw, err := files.ReadFile(path)
		if err != nil {
			return err
		}

		content := strings.NewReplacer(
			phModule, o.Module,
			phAppName, o.Name,
			phReplace, replaceLine,
		).Replace(string(raw))

		// 清理空占位符留下的多余空行
		content = strings.ReplaceAll(content, "\n\n\n", "\n\n")

		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dest, []byte(content), 0o644); err != nil {
			return err
		}
		return nil
	})
}

// Controller 生成控制器的源码，返回相对路径与内容。
// name 支持 "user"、"User"、"user_profile"、"UserProfile"。
func Controller(module, name string) (string, []byte, error) {
	if module == "" {
		module = "index"
	}
	typeName := Camel(name)
	if typeName == "" {
		return "", nil, fmt.Errorf("scaffold: controller name is empty")
	}

	fileName := Snake(typeName) + ".go"
	relPath := filepath.ToSlash(filepath.Join("app", module, "controller", fileName))

	content := fmt.Sprintf(`package controller

import rise "github.com/baibanser/risego-framework"

// %[1]s 控制器。
type %[1]s struct{}

// New%[1]s 创建控制器实例。控制器只放依赖，不放请求状态。
func New%[1]s() *%[1]s { return &%[1]s{} }

// Index 列表。
func (c *%[1]s) Index(ctx *rise.Context) (any, error) {
	return map[string]any{"action": "index"}, nil
}

// Show 详情。
func (c *%[1]s) Show(ctx *rise.Context) (any, error) {
	return map[string]any{"action": "show", "id": ctx.Param("id")}, nil
}
`, typeName)

	return relPath, []byte(content), nil
}

// RouteSnippet 返回注册该控制器所需的路由代码片段。
func RouteSnippet(module, name string) string {
	typeName := Camel(name)
	base := "/" + strings.ToLower(strings.TrimSuffix(typeName, "Controller"))
	ident := strings.ToLower(typeName[:1]) + typeName[1:]

	return fmt.Sprintf(`%[1]s := controller.New%[2]s()
app.Get("%[3]s", %[1]s.Index).Name("%[4]s.index")
app.Get("%[3]s/:id", %[1]s.Show).Name("%[4]s.show")`,
		ident, typeName, base, base[1:])
}

func lastSegment(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

// Camel 把 "user" / "user_profile" 转成 "User" / "UserProfile"。
func Camel(s string) string {
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == '_' || r == '-' || r == ' '
	})
	var b strings.Builder
	for _, p := range parts {
		if p == "" {
			continue
		}
		b.WriteString(strings.ToUpper(p[:1]))
		b.WriteString(p[1:])
	}
	return b.String()
}

// Snake 把 "UserProfile" 转成 "user_profile"。
func Snake(s string) string {
	var b strings.Builder
	runes := []rune(s)
	for i, r := range runes {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				prev := runes[i-1]
				nextLower := i+1 < len(runes) && runes[i+1] >= 'a' && runes[i+1] <= 'z'
				if (prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9') || (prev >= 'A' && prev <= 'Z' && nextLower) {
					b.WriteByte('_')
				}
			}
			b.WriteRune(r + ('a' - 'A'))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
