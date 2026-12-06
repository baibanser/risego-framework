package console

import (
	"fmt"
	"text/tabwriter"
)

// registerBuiltins 注册内置命令。
//
// 内置命令与用户命令放在同一张表里，只是帮助里分组显示——
// 这样「查命令」永远是同一个入口，不需要记哪些是框架自带。
func (k *Kernel) registerBuiltins() {
	k.Add(Command{
		Name:  "list",
		Usage: "list",
		Desc:  "列出全部命令",
		Run: func(c *Context) error {
			c.Printf("%s", k.Help())
			return nil
		},
	})

	k.Add(Command{
		Name:  "route:list",
		Usage: "route:list",
		Desc:  "列出已注册的路由",
		Run: func(c *Context) error {
			w := tabwriter.NewWriter(c.Out(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "METHOD\tPATH\tNAME")
			for _, r := range k.app.Routes() {
				fmt.Fprintf(w, "%s\t%s\t%s\n", r.Method, r.Path, r.Name)
			}
			return w.Flush()
		},
	})

	for _, name := range []string{"list", "route:list"} {
		k.builtin[name] = true
	}
}
