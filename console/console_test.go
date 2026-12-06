package console_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/console"
)

// newKernel 返回一个带输出缓冲的内核，便于断言输出。
func newKernel(t *testing.T) (*console.Kernel, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()

	var out, errOut bytes.Buffer
	k := console.New(rise.New()).SetOutput(&out, &errOut)
	return k, &out, &errOut
}

func TestRunCommand(t *testing.T) {
	k, out, _ := newKernel(t)

	var got []string
	k.Add(console.Command{
		Name: "echo",
		Run: func(c *console.Context) error {
			got = c.Args()
			return nil
		},
	})

	if code := k.Run([]string{"echo", "a", "b"}); code != 0 {
		t.Fatalf("退出码应为 0，实际 %d", code)
	}
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("位置参数不符: %#v", got)
	}
	if out.Len() != 0 {
		t.Fatalf("命令不应有额外输出: %q", out.String())
	}
}

func TestFlags(t *testing.T) {
	cases := []struct {
		name string
		argv []string
		want string
	}{
		{"空格分隔", []string{"x", "--limit", "5"}, "5"},
		{"等号", []string{"x", "--limit=7"}, "7"},
		{"短选项", []string{"x", "-l", "9"}, "9"},
		{"缺省", []string{"x"}, "10"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			k, _, _ := newKernel(t)

			var got string
			k.Add(console.Command{
				Name: "x",
				Flags: []console.Flag{
					{Name: "limit", Short: "l", Default: "10"},
				},
				Run: func(c *console.Context) error {
					got = c.Flag("limit")
					return nil
				},
			})

			if code := k.Run(tc.argv); code != 0 {
				t.Fatalf("退出码 %d", code)
			}
			if got != tc.want {
				t.Fatalf("limit = %q，期望 %q", got, tc.want)
			}
		})
	}
}

func TestBoolFlag(t *testing.T) {
	k, _, _ := newKernel(t)

	var force bool
	k.Add(console.Command{
		Name:  "x",
		Flags: []console.Flag{{Name: "force", Short: "f", Bool: true}},
		Run: func(c *console.Context) error {
			force = c.FlagBool("force")
			return nil
		},
	})

	if code := k.Run([]string{"x", "--force"}); code != 0 || !force {
		t.Fatalf("--force 未生效: code=%d force=%v", code, force)
	}

	if code := k.Run([]string{"x", "-f"}); code != 0 || !force {
		t.Fatalf("-f 未生效: code=%d force=%v", code, force)
	}

	force = true
	if code := k.Run([]string{"x"}); code != 0 || force {
		t.Fatalf("未传 --force 时应为 false: code=%d force=%v", code, force)
	}
}

// 布尔开关后面的值不该被当成它的参数。
func TestBoolFlagDoesNotEatNextArg(t *testing.T) {
	k, _, _ := newKernel(t)

	var args []string
	var force bool
	k.Add(console.Command{
		Name:  "x",
		Flags: []console.Flag{{Name: "force", Bool: true}},
		Run: func(c *console.Context) error {
			args = c.Args()
			force = c.FlagBool("force")
			return nil
		},
	})

	if code := k.Run([]string{"x", "--force", "post"}); code != 0 {
		t.Fatalf("退出码 %d", code)
	}
	if !force || len(args) != 1 || args[0] != "post" {
		t.Fatalf("force=%v args=%#v", force, args)
	}
}

// 拼错的选项必须报错：静默跑成默认值比报错难查得多。
func TestUnknownFlag(t *testing.T) {
	k, _, errOut := newKernel(t)
	k.Add(console.Command{
		Name:  "x",
		Flags: []console.Flag{{Name: "limit"}},
		Run:   func(c *console.Context) error { return nil },
	})

	if code := k.Run([]string{"x", "--limt", "5"}); code != 2 {
		t.Fatalf("未知选项应返回 2，实际 %d", code)
	}
	if !strings.Contains(errOut.String(), "未知选项 --limt") {
		t.Fatalf("错误信息不符: %q", errOut.String())
	}
}

func TestUnknownCommand(t *testing.T) {
	k, _, errOut := newKernel(t)

	if code := k.Run([]string{"nope"}); code != 1 {
		t.Fatalf("未知命令应返回 1，实际 %d", code)
	}
	if !strings.Contains(errOut.String(), `未知命令 "nope"`) {
		t.Fatalf("错误信息不符: %q", errOut.String())
	}
	// 未知命令时应该顺带打印可用命令，省一次 help
	if !strings.Contains(errOut.String(), "内置命令") {
		t.Fatalf("应附带帮助: %q", errOut.String())
	}
}

func TestCommandError(t *testing.T) {
	k, _, errOut := newKernel(t)
	k.Add(console.Command{
		Name: "fail",
		Run:  func(c *console.Context) error { return errors.New("磁盘满了") },
	})

	if code := k.Run([]string{"fail"}); code != 1 {
		t.Fatalf("命令出错应返回 1，实际 %d", code)
	}
	if !strings.Contains(errOut.String(), "磁盘满了") {
		t.Fatalf("错误信息未透出: %q", errOut.String())
	}
}

func TestHelp(t *testing.T) {
	k, out, _ := newKernel(t)
	k.Add(console.Command{
		Name:  "crawl:posts",
		Usage: "crawl:posts [--limit 10]",
		Desc:  "抓取文章",
		Flags: []console.Flag{
			{Name: "limit", Short: "l", Default: "10", Usage: "抓取条数"},
			{Name: "force", Bool: true, Usage: "覆盖已有"},
		},
		Run: func(c *console.Context) error { return nil },
	})

	// 顶层的 --help 列出命令
	if code := k.Run([]string{"--help"}); code != 0 {
		t.Fatalf("退出码 %d", code)
	}
	if !strings.Contains(out.String(), "crawl:posts") || !strings.Contains(out.String(), "抓取文章") {
		t.Fatalf("顶层帮助未列出命令: %q", out.String())
	}

	// 单个命令的帮助要有选项与默认值
	out.Reset()
	if code := k.Run([]string{"help", "crawl:posts"}); code != 0 {
		t.Fatalf("退出码 %d", code)
	}
	help := out.String()
	for _, want := range []string{"--limit <value>", "-l", "（默认 10）", "--force", "--"} {
		if !strings.Contains(help, want) {
			t.Fatalf("命令帮助缺少 %q:\n%s", want, help)
		}
	}

	// cmd --help 等价
	out.Reset()
	if code := k.Run([]string{"crawl:posts", "--help"}); code != 0 {
		t.Fatalf("退出码 %d", code)
	}
	if !strings.Contains(out.String(), "抓取条数") {
		t.Fatalf("--help 未生效: %q", out.String())
	}
}

// `--` 之后全部当位置参数，即使看起来像选项。
func TestDoubleDash(t *testing.T) {
	k, _, _ := newKernel(t)

	var args []string
	k.Add(console.Command{
		Name:  "x",
		Flags: []console.Flag{{Name: "limit"}},
		Run: func(c *console.Context) error {
			args = c.Args()
			return nil
		},
	})

	if code := k.Run([]string{"x", "--", "--limit", "-v"}); code != 0 {
		t.Fatalf("退出码 %d", code)
	}
	if len(args) != 2 || args[0] != "--limit" || args[1] != "-v" {
		t.Fatalf("-- 之后的参数处理不符: %#v", args)
	}
}

func TestRegisteredCommandsListed(t *testing.T) {
	k, out, _ := newKernel(t)
	k.Add(console.Command{Name: "aaa", Desc: "第一个", Run: func(c *console.Context) error { return nil }})
	k.Add(console.Command{Name: "zzz", Desc: "第二个", Run: func(c *console.Context) error { return nil }})

	if code := k.Run([]string{"list"}); code != 0 {
		t.Fatalf("退出码 %d", code)
	}

	body := out.String()
	// 自定义命令与内置命令分组显示
	if !strings.Contains(body, "可用命令:") || !strings.Contains(body, "内置命令:") {
		t.Fatalf("帮助分组不符:\n%s", body)
	}
	if strings.Index(body, "aaa") > strings.Index(body, "zzz") {
		t.Fatalf("命令应按名称排序:\n%s", body)
	}
}

func TestHas(t *testing.T) {
	k, _, _ := newKernel(t)
	k.Add(console.Command{Name: "crawl", Run: func(c *console.Context) error { return nil }})

	if !k.Has("crawl") {
		t.Fatal("Has 应返回 true")
	}
	if k.Has("nope") {
		t.Fatal("Has 应返回 false")
	}
}

// 选项值里带等号：只切第一个 =，剩下的都算值。
func TestFlagValueWithEquals(t *testing.T) {
	k, _, _ := newKernel(t)

	var got string
	k.Add(console.Command{
		Name:  "x",
		Flags: []console.Flag{{Name: "dsn"}},
		Run: func(c *console.Context) error {
			got = c.Flag("dsn")
			return nil
		},
	})

	if code := k.Run([]string{"x", "--dsn=host=127.0.0.1 port=5432"}); code != 0 {
		t.Fatalf("退出码 %d", code)
	}
	if got != "host=127.0.0.1 port=5432" {
		t.Fatalf("值为 %q", got)
	}
}
