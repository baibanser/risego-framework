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

		// 操作系统垃圾文件不进新项目：embed 是 all: 前缀，Finder 在
		// skeleton 目录里留下的 .DS_Store 也会被打进二进制，这里兜底过滤。
		base := filepath.Base(path)
		if base == ".DS_Store" || base == "Thumbs.db" || base == "desktop.ini" {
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
// rise:ignore  ← 需要路径参数，请在 route/web.go 手写注册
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
app.Get("%[3]s/:id", %[1]s.Show).Name("%[4]s.show")`,
		ident, typeName, base, base[1:])
}

// Validator 生成验证器骨架，返回相对路径与内容。
//
//	rise make:validate index/User
//	  → app/index/validate/user.go
//
// 生成的类型实现 Validate(rules) 便于在控制器里一行调用。
func Validator(module, name string) (string, []byte, error) {
	if module == "" {
		module = "index"
	}
	typeName := Camel(name)
	if typeName == "" {
		return "", nil, fmt.Errorf("scaffold: validator name is empty")
	}

	fileName := Snake(typeName) + ".go"
	relPath := filepath.ToSlash(filepath.Join("app", module, "validate", fileName))

	content := fmt.Sprintf(`package validate

import v "github.com/baibanser/risego-framework/validate"

// %[1]sRules 是 %[1]s 的校验规则。
//
// 规则语法与 ThinkPHP 一致，可直接从旧项目照抄：
//
//	"name":  "require|max:25",
//	"email": "require|email|unique:user,email",
//
// 注意：unique 需要数据库连接，用 c.Validate() 调用时会自动注入。
func %[1]sRules() v.Rules {
	return v.Rules{
		"name": "require|max:25",
	}
}

// %[1]sScenes 是场景定义（对应 ThinkPHP 的 $scene）。
//
// 场景只校验列出的字段，未列出的跳过：
//
//	"edit": {"name"},
func %[1]sScenes(vt *v.Validator) *v.Validator {
	return vt.Scene("edit", "name")
}
`, typeName)

	return relPath, []byte(content), nil
}

// Middleware 生成中间件骨架。
//
//	rise make:middleware Auth
//	  → middleware/auth.go
//
// 中间件放在项目根的 middleware/ 目录而不是 app/<module>/，
// 因为同一个中间件通常被多个模块复用。
func Middleware(name string) (string, []byte, error) {
	typeName := Camel(name)
	if typeName == "" {
		return "", nil, fmt.Errorf("scaffold: middleware name is empty")
	}

	fileName := Snake(typeName) + ".go"
	relPath := filepath.ToSlash(filepath.Join("middleware", fileName))

	content := fmt.Sprintf(`package middleware

import rise "github.com/baibanser/risego-framework"

// %[1]s 中间件。
//
// rise.Middleware 是函数类型，所以中间件就是一个普通函数：
//
//	app.Use(middleware.%[1]s())
//
// 需要放行时 return next()；需要拦截时直接写响应并 return c.Abort()。
//
// 拦截示例（注意必须 c.Abort()，否则框架会再写一次响应，
// 日志里会出现 superfluous WriteHeader）：
//
//	if c.Session().Get("uid") == nil {
//	    _ = c.Redirect("/login").WriteTo(c.Writer)
//	    return c.Abort()
//	}
//	return next()
func %[1]s() rise.Middleware {
	return func(c *rise.Context, next rise.Next) error {
		// 在 next() 之前做前置处理
		if err := next(); err != nil {
			return err
		}
		// 在 next() 之后做后置处理（此时响应可能已写出）
		return nil
	}
}
`, typeName)

	return relPath, []byte(content), nil
}

// Command 生成控制台命令骨架。
//
//	rise make:command SyncUser
//	  → command/sync_user.go
func Command(name string) (string, []byte, error) {
	typeName := Camel(name)
	if typeName == "" {
		return "", nil, fmt.Errorf("scaffold: command name is empty")
	}

	fileName := Snake(typeName) + ".go"
	relPath := filepath.ToSlash(filepath.Join("command", fileName))
	cmdName := strings.ToLower(strings.ReplaceAll(Snake(strings.TrimSuffix(typeName, "Command")), "_", ":"))

	content := fmt.Sprintf(`package command

import (
	"fmt"

	"github.com/baibanser/risego-framework/console"
)

// %[1]s 返回命令定义。
//
// 注册：在 main.go 里
//
//	if len(os.Args) > 1 {
//	    k := console.New(app)
//	    k.Add(command.%[1]s())
//	    os.Exit(k.Run(os.Args[1:]))
//	}
//
// 运行：go run . %[2]s
//
// Flags 里声明过的选项才能用，未声明的会被直接拒绝——
// 这样把 --limt 打成 --limit 时能立刻发现，而不是静默当成默认值。
func %[1]s() console.Command {
	return console.Command{
		Name:  %[2]q,
		Usage: "%[2]s [--limit N]",
		Desc:  "在这里写一句说明",
		Flags: []console.Flag{
			{Name: "limit", Short: "l", Default: "10", Usage: "处理条数"},
			{Name: "force", Short: "f", Bool: true, Usage: "强制执行"},
		},
		Run: func(c *console.Context) error {
			limit := c.FlagInt("limit")
			force := c.FlagBool("force")
			fmt.Printf("%%s: limit=%%d force=%%v\n", %[2]q, limit, force)
			return nil
		},
	}
}
`, typeName, cmdName)

	return relPath, []byte(content), nil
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
