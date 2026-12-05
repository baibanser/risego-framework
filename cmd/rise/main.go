// Command rise 是 RiseGo 的命令行工具。
//
//	rise new <name>            创建应用骨架
//	rise run [addr]            启动开发服务器
//	rise route:list            列出路由
//	rise make:controller <m/N> 生成控制器
//	rise version               查看版本
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/baibanser/risego-framework/internal/routegen"
	"github.com/baibanser/risego-framework/scaffold"
)

const (
	version     = "0.1.0-dev"
	frameworkID = "github.com/baibanser/risego-framework"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}

	args := os.Args[2:]
	switch os.Args[1] {
	case "new":
		cmdNew(args)
	case "run":
		cmdRun(args)
	case "route:list":
		cmdRouteList()
	case "route:gen":
		cmdRouteGen()
	case "make:controller":
		cmdMakeController(args)
	case "version", "-v", "--version":
		fmt.Println("rise", version)
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "未知命令: %s\n\n", os.Args[1])
		usage()
		os.Exit(1)
	}
}

func usage() {
	fmt.Print(`RiseGo CLI ` + version + `

用法:
  rise new <name> [--module <path>] [--framework <path>]
        创建应用骨架。--framework 指向本地框架源码时会写入 replace。
  rise run [addr]
        启动开发服务器（等价于 go run .）
  rise route:list
        列出路由（等价于 go run . routes）
  rise route:gen
        扫描 app/*/controller，生成 route/gen.go（零反射）
  rise make:controller <module/Name>
        生成控制器，并打印注册代码片段
  rise version
        查看版本
`)
}

func cmdNew(args []string) {
	name, module, framework := parseNewArgs(args)
	if name == "" {
		fatal("用法: rise new <name> [--module <path>] [--framework <path>]")
	}
	if module == "" {
		module = name
	}
	if framework == "" {
		framework = detectFrameworkPath()
	}

	if err := scaffold.Create(name, scaffold.Options{
		Module:        module,
		Name:          filepath.Base(name),
		FrameworkPath: framework,
	}); err != nil {
		fatal(err.Error())
	}

	fmt.Printf("✓ 已创建 %s\n", name)
	if framework != "" {
		fmt.Printf("  框架指向本地源码: %s\n", framework)
	}

	if err := run(name, "go", "mod", "tidy"); err != nil {
		fmt.Printf("! go mod tidy 失败，请手动执行（错误: %v）\n", err)
	} else {
		fmt.Println("✓ 依赖已就绪")
	}

	// 立即生成一次控制器路由，保证新项目开箱即可访问
	if res, err := routegen.Write(name); err != nil {
		fmt.Printf("! 生成路由失败（可稍后执行 rise route:gen）: %v\n", err)
	} else {
		fmt.Printf("✓ 已生成 %d 条控制器路由\n", res.RouteCount)
	}

	fmt.Printf("\n下一步:\n  cd %s\n  go run .\n\n或者:\n  cd %s && rise run\n", name, name)
}

// parseNewArgs 支持标志出现在任意位置，比 flag 包更适合子命令。
func parseNewArgs(args []string) (name, module, framework string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--module" || a == "-m":
			if i+1 < len(args) {
				module = args[i+1]
				i++
			}
		case strings.HasPrefix(a, "--module="):
			module = strings.TrimPrefix(a, "--module=")
		case a == "--framework" || a == "-f":
			if i+1 < len(args) {
				framework = args[i+1]
				i++
			}
		case strings.HasPrefix(a, "--framework="):
			framework = strings.TrimPrefix(a, "--framework=")
		case strings.HasPrefix(a, "-"):
			fatal("未知参数: " + a)
		default:
			if name == "" {
				name = a
			}
		}
	}
	return
}

// detectFrameworkPath 猜测本地框架源码目录：
// 1) 环境变量 RISEGO_PATH
// 2) 当前目录本身就是框架仓库
func detectFrameworkPath() string {
	if p := os.Getenv("RISEGO_PATH"); p != "" {
		return p
	}
	raw, err := os.ReadFile("go.mod")
	if err != nil {
		return ""
	}
	if strings.Contains(string(raw), "module "+frameworkID) {
		abs, err := filepath.Abs(".")
		if err == nil {
			return abs
		}
	}
	return ""
}

func cmdRun(args []string) {
	requireAppDir()
	goArgs := append([]string{"run", "."}, args...)
	if err := run("", "go", goArgs...); err != nil {
		fatal(err.Error())
	}
}

// cmdRouteGen 扫描控制器并生成路由注册代码。
func cmdRouteGen() {
	requireAppDir()

	res, err := routegen.Write(".")
	if err != nil {
		fatal(err.Error())
	}

	fmt.Printf("✓ 已生成 route/gen.go：%d 个控制器，%d 条路由\n", len(res.Controllers), res.RouteCount)
	for _, c := range res.Controllers {
		fmt.Printf("  %s.%s → %s\n", c.Module, c.Type, displayBase(c.BasePath))
	}
	fmt.Println("\n重启服务后生效；route/web.go 里仍可追加自定义路由。")
}

func displayBase(base string) string {
	if base == "" {
		return "/"
	}
	return base
}

func cmdRouteList() {
	requireAppDir()
	if err := run("", "go", "run", ".", "routes"); err != nil {
		fatal(err.Error())
	}
}

func cmdMakeController(args []string) {
	if len(args) < 1 {
		fatal("用法: rise make:controller <module/Name>\n例如: rise make:controller index/User")
	}

	spec := args[0]
	module, name := "index", spec
	if i := strings.IndexByte(spec, '/'); i >= 0 {
		module, name = spec[:i], spec[i+1:]
	}

	rel, content, err := scaffold.Controller(module, name)
	if err != nil {
		fatal(err.Error())
	}

	if _, err := os.Stat(rel); err == nil {
		fatal("文件已存在: " + rel)
	}
	if err := os.MkdirAll(filepath.Dir(rel), 0o755); err != nil {
		fatal(err.Error())
	}
	if err := os.WriteFile(rel, content, 0o644); err != nil {
		fatal(err.Error())
	}

	fmt.Printf("✓ 已生成 %s\n", rel)
	fmt.Printf("\nShow 需要路径参数，生成器无法推断，请在 route/web.go 手写：\n\n%s\n",
		indent(scaffold.RouteSnippet(module, name), "    "))

	// 只有在 route/web.go 还没引入该模块时才提示 import
	if raw, err := os.ReadFile(filepath.Join("route", "web.go")); err == nil {
		if !strings.Contains(string(raw), "/app/"+module+"/controller") {
			fmt.Printf("\n并加上 import：\n    \"<module>/app/%s/controller\"\n", module)
		}
	}

	// 在应用目录里顺手重新生成路由，新增的 Index 立刻可用
	if _, statErr := os.Stat("go.mod"); statErr == nil {
		if res, genErr := routegen.Write("."); genErr == nil {
			fmt.Printf("\n✓ Index 已自动注册（共 %d 条路由），无需手写\n", res.RouteCount)
		} else {
			fmt.Printf("\n! 生成路由失败，可稍后执行 rise route:gen（%v）\n", genErr)
		}
	}
}

func requireAppDir() {
	if _, err := os.Stat("go.mod"); err != nil {
		fatal("当前目录没有 go.mod，请先 cd 到应用目录，或执行 rise new <name>")
	}
}

func run(dir, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	return cmd.Run()
}

func indent(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = prefix + l
		}
	}
	return strings.Join(lines, "\n")
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, "✗ "+msg)
	os.Exit(1)
}
