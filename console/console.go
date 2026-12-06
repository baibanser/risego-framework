// Package console 提供命令行命令的注册与分发。
//
// 对应 ThinkPHP 的 `php think`：
//
//	k := console.New(app)
//	k.Add(cmd.CrawlPosts(), cmd.CleanLogs())
//	os.Exit(k.Run(os.Args[1:]))
//
// 设计取舍：不引入 cobra。框架的直接依赖已经控制在三个（pgx / yaml / go-redis），
// 而命令解析这件事手写 150 行就够——需要的只是「命令名 + 位置参数 + 选项」。
package console

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	rise "github.com/baibanser/risego-framework"
)

// Command 是一个命令定义。
//
// 用法（不实现接口，用函数返回结构体即可）：
//
//	func CrawlPosts() console.Command {
//	    return console.Command{
//	        Name:  "crawl:posts",
//	        Usage: "crawl:posts [--limit 20]",
//	        Desc:  "抓取文章",
//	        Flags: []console.Flag{
//	            {Name: "limit", Short: "l", Default: "10", Usage: "抓取条数"},
//	        },
//	        Run: func(c *console.Context) error {
//	            n := c.FlagInt("limit")
//	            return nil
//	        },
//	    }
//	}
type Command struct {
	Name  string // 命令名，建议用冒号分层：crawl:posts
	Usage string // 用法串，显示在帮助里
	Desc  string // 一句话说明
	Flags []Flag // 选项声明
	Run   func(c *Context) error
}

// Flag 是命令选项。
type Flag struct {
	Name    string // 长名，不含 --
	Short   string // 短名，单个字符，不含 -
	Default string // 默认值
	Bool    bool   // 布尔开关：--force 不带值
	Usage   string // 帮助里显示的说明
}

// Kernel 负责解析参数并分发命令。
type Kernel struct {
	app  *rise.App
	cmds map[string]Command

	out io.Writer
	err io.Writer

	// 内置命令标记，帮助里单独分组
	builtin map[string]bool
}

// New 创建命令内核。app 用于命令里访问 DB / 配置 / 日志。
func New(app *rise.App) *Kernel {
	k := &Kernel{
		app:     app,
		cmds:    map[string]Command{},
		builtin: map[string]bool{},
		out:     os.Stdout,
		err:     os.Stderr,
	}
	k.registerBuiltins()
	return k
}

// SetOutput 替换输出目标（测试用）。
func (k *Kernel) SetOutput(out, errOut io.Writer) *Kernel {
	if out != nil {
		k.out = out
	}
	if errOut != nil {
		k.err = errOut
	}
	return k
}

// Add 注册命令。同名命令会覆盖先前注册的。
func (k *Kernel) Add(cmds ...Command) *Kernel {
	for _, c := range cmds {
		if c.Name == "" {
			panic("console: command name must not be empty")
		}
		if c.Run == nil {
			panic("console: command " + c.Name + " has no Run function")
		}
		k.cmds[c.Name] = c
	}
	return k
}

// Has 报告命令是否已注册（用于判断入口是否该交给 console）。
func (k *Kernel) Has(name string) bool {
	_, ok := k.cmds[name]
	return ok
}

// Run 执行命令，返回进程退出码。
//
// 参数为空时打印帮助并返回 0——直接 `go run .` 不带参数时，
// 调用方应该走 HTTP 服务而不是这里，所以这个分支只用于交互式探索。
func (k *Kernel) Run(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(k.out, k.Help())
		return 0
	}

	name := args[0]

	// `--help` 与 `-h` 作为全局选项
	if name == "--help" || name == "-h" || name == "help" {
		if len(args) > 1 {
			return k.showHelp(args[1])
		}
		fmt.Fprint(k.out, k.Help())
		return 0
	}

	cmd, ok := k.cmds[name]
	if !ok {
		fmt.Fprintf(k.err, "未知命令 %q\n\n", name)
		fmt.Fprint(k.err, k.Help())
		return 1
	}

	// `cmd --help`
	for _, a := range args[1:] {
		if a == "--help" || a == "-h" {
			return k.showHelp(name)
		}
		if a == "--" {
			break
		}
	}

	c, err := k.parse(cmd, args[1:])
	if err != nil {
		fmt.Fprintf(k.err, "%s: %v\n\n", name, err)
		fmt.Fprintf(k.err, "用法: %s\n", usageOf(cmd))
		return 2
	}

	if err := cmd.Run(c); err != nil {
		fmt.Fprintf(k.err, "%s: %v\n", name, err)
		return 1
	}
	return 0
}

func (k *Kernel) showHelp(name string) int {
	cmd, ok := k.cmds[name]
	if !ok {
		fmt.Fprintf(k.err, "未知命令 %q\n", name)
		return 1
	}
	fmt.Fprint(k.out, k.commandHelp(cmd))
	return 0
}

// parse 解析命令参数。
//
// 未声明的选项会报错而不是静默忽略：拼错选项名（--limt）时
// 静默跑成默认值，比直接报错难查得多。
func (k *Kernel) parse(cmd Command, argv []string) (*Context, error) {
	c := &Context{
		app:   k.app,
		flags: make(map[string]string, len(cmd.Flags)),
		out:   k.out,
		err:   k.err,
	}

	known := make(map[string]Flag, len(cmd.Flags))
	short := make(map[string]string, len(cmd.Flags))
	for _, f := range cmd.Flags {
		known[f.Name] = f
		c.flags[f.Name] = f.Default
		if f.Short != "" {
			short[f.Short] = f.Name
		}
	}

	for i := 0; i < len(argv); i++ {
		a := argv[i]

		// `--` 之后全部视为位置参数
		if a == "--" {
			c.args = append(c.args, argv[i+1:]...)
			break
		}

		if strings.HasPrefix(a, "--") {
			key, val, hasVal := strings.Cut(a[2:], "=")
			f, ok := known[key]
			if !ok {
				return nil, fmt.Errorf("未知选项 --%s", key)
			}
			if !hasVal {
				if f.Bool {
					val = "true"
				} else if i+1 < len(argv) {
					i++
					val = argv[i]
				} else {
					return nil, fmt.Errorf("选项 --%s 需要一个值", key)
				}
			}
			c.flags[key] = val
			continue
		}

		if strings.HasPrefix(a, "-") && len(a) > 1 {
			letters := a[1:]
			// 只支持单字符短选项；-abc 这种组合写法不猜，直接报错
			if len(letters) > 1 {
				return nil, fmt.Errorf("短选项不支持组合写法: %s", a)
			}
			long, ok := short[letters]
			if !ok {
				return nil, fmt.Errorf("未知选项 -%s", letters)
			}
			f := known[long]
			if f.Bool {
				c.flags[long] = "true"
				continue
			}
			if i+1 >= len(argv) {
				return nil, fmt.Errorf("选项 -%s 需要一个值", letters)
			}
			i++
			c.flags[long] = argv[i]
			continue
		}

		c.args = append(c.args, a)
	}

	return c, nil
}

// Help 返回全部命令的帮助文本。
func (k *Kernel) Help() string {
	var builtin, custom []string
	for name := range k.cmds {
		if k.builtin[name] {
			builtin = append(builtin, name)
		} else {
			custom = append(custom, name)
		}
	}
	sort.Strings(builtin)
	sort.Strings(custom)

	var b strings.Builder
	b.WriteString("用法: <app> <command> [args] [options]\n\n")

	if len(custom) > 0 {
		b.WriteString("可用命令:\n")
		for _, n := range custom {
			writeRow(&b, n, k.cmds[n].Desc)
		}
		b.WriteString("\n")
	}

	b.WriteString("内置命令:\n")
	for _, n := range builtin {
		writeRow(&b, n, k.cmds[n].Desc)
	}

	b.WriteString("\n不带参数运行则启动 HTTP 服务。\n")
	b.WriteString("查看某个命令的选项: <app> help <command>\n")
	return b.String()
}

// commandHelp 返回单个命令的帮助。
func (k *Kernel) commandHelp(cmd Command) string {
	var b strings.Builder

	b.WriteString("用法: " + usageOf(cmd) + "\n")
	if cmd.Desc != "" {
		b.WriteString("\n" + cmd.Desc + "\n")
	}

	if len(cmd.Flags) > 0 {
		b.WriteString("\n选项:\n")
		for _, f := range cmd.Flags {
			label := "--" + f.Name
			if f.Short != "" {
				label = "-" + f.Short + ", " + label
			}
			if !f.Bool {
				label += " <value>"
			}
			desc := f.Usage
			if f.Default != "" {
				desc += "（默认 " + f.Default + "）"
			}
			writeRow(&b, label, desc)
		}
	}
	return b.String()
}

func usageOf(cmd Command) string {
	if cmd.Usage != "" {
		return cmd.Usage
	}
	return cmd.Name
}

// writeRow 输出 "名称  说明" 的两列文本。
func writeRow(b *strings.Builder, name, desc string) {
	fmt.Fprintf(b, "  %-22s %s\n", name, desc)
}
