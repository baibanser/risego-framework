// Command rise 是 RiseGo 的命令行工具。
//
//	rise new <name>            创建应用骨架
//	rise run [addr]            启动开发服务器
//	rise route:list            列出路由
//	rise make:controller <m/N> 生成控制器
//	rise version               查看版本
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/internal/modelgen"
	"github.com/baibanser/risego-framework/internal/routegen"
	"github.com/baibanser/risego-framework/internal/schemainspect"
	"github.com/baibanser/risego-framework/scaffold"
)

const frameworkID = "github.com/baibanser/risego-framework"

// version 由构建时注入（Release workflow 用 -ldflags "-X main.version=<tag>"）：
//
//	go build -ldflags "-X main.version=v0.2.0" ./cmd/rise
//
// 用 var 而不是 const，否则 ldflags 改不了——发布二进制里版本号会永远是 dev。
// 这里的默认值是源码构建（无 ldflags）时的兜底。
var version = "0.2.0"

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
	case "make:validate":
		cmdMakeValidate(args)
	case "make:middleware":
		cmdMakeMiddleware(args)
	case "make:command":
		cmdMakeCommand(args)
	case "clear":
		cmdClear()
	case "db:inspect":
		cmdDBInspect(args)
	case "make:model":
		cmdMakeModel(args)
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
  rise run [addr] [command...]
        启动开发服务器；带命令时转发给应用（如 rise run route:list）
  rise route:list
        列出路由（等价于 go run . route:list）
  rise route:gen
        扫描 app/*/controller，生成 route/gen.go（零反射）
  rise make:controller <module/Name>
        生成控制器，并打印注册代码片段
  rise make:validate <module/Name>
        生成验证器（规则 + 场景）
  rise make:middleware <Name>
        生成中间件
  rise make:command <Name>
        生成控制台命令
  rise clear
        清空 runtime 目录（日志与缓存产物）
  rise db:inspect [table...] [--out dir] [--package name] [--schema s] [--force]
        读数据库表结构，生成 Go 模型（含外键关联）
  rise make:model [module/]Name
        生成单个表的模型（表名 = Name 的 snake_case）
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

	// 兼容 rise run :9000：地址不再通过参数传给 main，
	// 改为环境变量覆盖配置（main 的参数位让给子命令）。
	if len(args) > 0 && strings.HasPrefix(args[0], ":") {
		if err := os.Setenv("APP_ADDR", args[0]); err != nil {
			fatal(err.Error())
		}
		args = args[1:]
	}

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
	if err := run("", "go", "run", ".", "route:list"); err != nil {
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

// inspectOptions 是 db:inspect / make:model 共用的参数。
type inspectOptions struct {
	Out     string
	Package string
	Schema  string
	Force   bool
	Tables  []string
}

// cmdDBInspect 读库结构生成模型。
func cmdDBInspect(args []string) {
	requireAppDir()
	opt := parseInspectArgs(args)

	if _, err := runInspect(opt); err != nil {
		fatal(err.Error())
	}
}

// cmdMakeModel 生成单个表的模型（对应 ThinkPHP 的 make:model）。
//
//	rise make:model index/User   → 表 user，输出 app/index/model/user.go
func cmdMakeModel(args []string) {
	requireAppDir()

	var positional []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			fatal("未知参数: " + a + "（make:model 只接受 [module/]Name）")
		}
		positional = append(positional, a)
	}
	if len(positional) == 0 {
		fatal("用法: rise make:model [module/]Name")
	}

	module, name := "index", positional[0]
	if i := strings.LastIndex(name, "/"); i >= 0 {
		module, name = name[:i], name[i+1:]
	}
	if module == "" || name == "" {
		fatal("参数格式应为 [module/]Name，例如 index/User")
	}

	table := modelgen.Snake(name)
	out := filepath.Join("app", module, "model")

	opt := inspectOptions{
		Out:    out,
		Tables: []string{table},
	}

	fmt.Printf("表 %-20s → %s\n", table, out)

	n, err := runInspect(opt)
	if err != nil {
		// 表不存在的概率远高于其他错误，单独给一句可操作的建议
		if strings.Contains(err.Error(), "表不存在") {
			fatal(err.Error() + "\n  先确认表名（rise db:inspect 可列出全部表），或直接改 config/database.yaml 的库名")
		}
		fatal(err.Error())
	}
	if n > 0 {
		fmt.Printf("\n下一步：在控制器里用 orm.Of[%s](conn) 查询，或手写关联方法。\n", name)
	}
}

func parseInspectArgs(args []string) inspectOptions {
	opt := inspectOptions{Out: "app/model", Schema: "public"}

	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--force" || a == "-f":
			opt.Force = true
		case a == "--out" || a == "-o":
			i++
			if i < len(args) {
				opt.Out = args[i]
			}
		case a == "--package" || a == "-p":
			i++
			if i < len(args) {
				opt.Package = args[i]
			}
		case a == "--schema":
			i++
			if i < len(args) {
				opt.Schema = args[i]
			}
		case strings.HasPrefix(a, "--out="):
			opt.Out = strings.TrimPrefix(a, "--out=")
		case strings.HasPrefix(a, "--package="):
			opt.Package = strings.TrimPrefix(a, "--package=")
		case strings.HasPrefix(a, "--schema="):
			opt.Schema = strings.TrimPrefix(a, "--schema=")
		case strings.HasPrefix(a, "-"):
			fatal("未知参数: " + a)
		default:
			opt.Tables = append(opt.Tables, a)
		}
	}

	if opt.Package == "" {
		opt.Package = filepath.Base(opt.Out)
	}
	return opt
}

// runInspect 扫描并写文件，返回生成的文件数。
func runInspect(opt inspectOptions) (int, error) {
	if opt.Schema == "" {
		opt.Schema = "public"
	}

	// 复用应用自身的配置加载：CLI 与服务器读同一份 config/*.yaml。
	app := rise.New()
	if err := app.Boot(rise.WithBasePath(".")); err != nil {
		return 0, fmt.Errorf("加载配置失败: %w", err)
	}
	defer app.Close()

	conn, err := app.DB()
	if err != nil {
		return 0, fmt.Errorf("连接数据库失败: %w（检查 config/database.yaml）", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	s, err := schemainspect.Inspect(ctx, conn, opt.Schema)
	if err != nil {
		return 0, err
	}

	if len(opt.Tables) > 0 {
		want := map[string]bool{}
		for _, t := range opt.Tables {
			want[t] = true
		}
		var kept []schemainspect.Table
		for _, t := range s.Tables {
			if want[t.Name] {
				kept = append(kept, t)
				delete(want, t.Name)
			}
		}
		if len(want) > 0 {
			var missing []string
			for t := range want {
				missing = append(missing, t)
			}
			sort.Strings(missing)
			return 0, fmt.Errorf("表不存在: %s", strings.Join(missing, ", "))
		}
		s.Tables = kept
	}

	cols := 0
	selected := map[string]bool{}
	for _, t := range s.Tables {
		cols += len(t.Columns)
		selected[t.Name] = true
	}

	// 外键只统计涉及本次生成表的那些，否则 make:model 单表也会报全库的数字
	fks := 0
	for _, fk := range s.FKs {
		if selected[fk.FromTable] || selected[fk.ToTable] {
			fks++
		}
	}
	fmt.Printf("扫描 schema %s：%d 张表，%d 个字段，%d 条外键\n", opt.Schema, len(s.Tables), cols, fks)

	if len(s.Tables) == 0 {
		return 0, nil
	}

	files, err := modelgen.Generate(s, modelgen.Options{
		Package:       opt.Package,
		FrameworkPath: frameworkID,
	})
	if err != nil {
		return 0, err
	}

	if err := os.MkdirAll(opt.Out, 0o755); err != nil {
		return 0, fmt.Errorf("创建目录失败: %w", err)
	}

	created, skipped := 0, 0
	for _, f := range files {
		path := filepath.Join(opt.Out, f.Path)

		if _, err := os.Stat(path); err == nil && !opt.Force {
			fmt.Printf("  跳过 %s（已存在；--force 覆盖）\n", path)
			skipped++
			continue
		}
		if err := os.WriteFile(path, f.Content, 0o644); err != nil {
			return created, fmt.Errorf("写入失败 %s: %w", path, err)
		}
		fmt.Printf("  + %s\n", path)
		created++
	}

	if skipped > 0 {
		fmt.Printf("\n共 %d 个文件：新建 %d，跳过 %d\n", len(files), created, skipped)
	}
	fmt.Println("\n类型名由表名单数化推测，不对就直接改（TableName 返回的是字面表名，改名不影响映射）。")
	fmt.Println("生成后请执行 go build ./... 检查——类型映射可能有需要手工调整的地方（注释里标了）。")
	return created, nil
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

// writeScaffold 是三个 make 命令共用的落盘逻辑。
//
// 抽出来是因为它们的差异只在「调用哪个生成器」，避免三份重复的
// Stat/MkdirAll/WriteFile 与错误提示。
func writeScaffold(rel string, content []byte, hint string) {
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
	if hint != "" {
		fmt.Printf("\n%s\n", hint)
	}
}

// cmdMakeValidate 生成验证器。
func cmdMakeValidate(args []string) {
	if len(args) < 1 {
		fatal("用法: rise make:validate <module/Name>\n例如: rise make:validate index/User")
	}

	spec := args[0]
	module, name := "index", spec
	if i := strings.IndexByte(spec, '/'); i >= 0 {
		module, name = spec[:i], spec[i+1:]
	}

	rel, content, err := scaffold.Validator(module, name)
	if err != nil {
		fatal(err.Error())
	}

	writeScaffold(rel, content, "在控制器里这样用（unique 规则会自动拿数据库连接）：\n"+
		"    if err := c.Validate(validate.UserRules(), \"edit\"); err != nil {\n"+
		"        return c.Error(err.Error())\n"+
		"    }")
}

// cmdMakeMiddleware 生成中间件。
func cmdMakeMiddleware(args []string) {
	if len(args) < 1 {
		fatal("用法: rise make:middleware <Name>\n例如: rise make:middleware Auth")
	}

	rel, content, err := scaffold.Middleware(args[0])
	if err != nil {
		fatal(err.Error())
	}

	typeName := scaffold.Camel(args[0])
	writeScaffold(rel, content, "注册：\n"+
		"    app.Use(middleware."+typeName+"())              // 全局\n"+
		"    app.Group(\"/admin\", ...).Middleware(middleware."+typeName+"())  // 分组")
}

// cmdMakeCommand 生成控制台命令。
func cmdMakeCommand(args []string) {
	if len(args) < 1 {
		fatal("用法: rise make:command <Name>\n例如: rise make:command SyncUser")
	}

	rel, content, err := scaffold.Command(args[0])
	if err != nil {
		fatal(err.Error())
	}

	typeName := scaffold.Camel(args[0])
	writeScaffold(rel, content, "注册（main.go）：\n"+
		"    if len(os.Args) > 1 {\n"+
		"        k := console.New(app)\n"+
		"        k.Add(command."+typeName+"())\n"+
		"        os.Exit(k.Run(os.Args[1:]))\n"+
		"    }")
}

// cmdClear 清空 runtime 目录。
//
// 只删 runtime 下的内容，不删目录本身——很多进程（日志、缓存）
// 依赖目录存在。也不删 storage（用户上传的文件不该被清缓存动作波及）。
func cmdClear() {
	const dir = "runtime"

	if _, err := os.Stat(dir); err != nil {
		fmt.Println("runtime 目录不存在，无需清理")
		return
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		fatal(err.Error())
	}

	removed := 0
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if err := os.RemoveAll(path); err != nil {
			fatal("删除 " + path + " 失败: " + err.Error())
		}
		removed++
	}

	fmt.Printf("✓ 已清空 runtime（%d 项）\n", removed)
}
