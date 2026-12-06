package console

import (
	"context"
	"fmt"
	"io"
	"strconv"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/config"
	"github.com/baibanser/risego-framework/db/pgx"
	"github.com/baibanser/risego-framework/log"
)

// Context 是命令的执行环境。
//
// 与 HTTP 的 *rise.Context 分开：命令没有请求，但需要 DB / 配置 / 日志，
// 以及位置参数与选项。
type Context struct {
	app   *rise.App
	args  []string
	flags map[string]string
	out   io.Writer
	err   io.Writer
}

// App 返回所属应用。
func (c *Context) App() *rise.App { return c.app }

// DB 返回数据库连接（首次调用时按配置建池）。
func (c *Context) DB() (*pgx.Conn, error) { return c.app.DB() }

// Config 返回配置。
func (c *Context) Config() *config.Config { return c.app.Config() }

// Log 返回日志器。
func (c *Context) Log() *log.Logger { return c.app.Log() }

// Context 返回用于数据库查询与取消的 context。
//
// 默认是 Background：命令可能长时间运行，不该套固定超时。
// 需要时自行 ctx, cancel := context.WithTimeout(c.Context(), ...)。
func (c *Context) Context() context.Context { return context.Background() }

// Args 返回全部位置参数。
func (c *Context) Args() []string { return c.args }

// Arg 返回第 i 个位置参数，越界返回空串。
func (c *Context) Arg(i int) string {
	if i < 0 || i >= len(c.args) {
		return ""
	}
	return c.args[i]
}

// Flag 返回选项值（字符串）。
func (c *Context) Flag(name string) string { return c.flags[name] }

// FlagInt 返回整数选项，解析失败时用 def。
func (c *Context) FlagInt(name string, def ...int) int {
	raw, ok := c.flags[name]
	if !ok || raw == "" {
		if len(def) > 0 {
			return def[0]
		}
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		if len(def) > 0 {
			return def[0]
		}
		return 0
	}
	return n
}

// FlagBool 返回布尔选项。--force / --force=true / --force=1 都算真。
func (c *Context) FlagBool(name string) bool {
	switch c.flags[name] {
	case "1", "true", "TRUE", "True", "yes", "on":
		return true
	}
	return false
}

// Out 返回标准输出（用于交给 json.Encoder 之类的场景）。
func (c *Context) Out() io.Writer { return c.out }

// Printf 输出到 stdout。
func (c *Context) Printf(format string, a ...any) { fmt.Fprintf(c.out, format, a...) }

// Println 输出一行到 stdout。
func (c *Context) Println(a ...any) { fmt.Fprintln(c.out, a...) }

// Errorf 输出到 stderr（不影响退出码，返回值里再决定）。
func (c *Context) Errorf(format string, a ...any) { fmt.Fprintf(c.err, format, a...) }
