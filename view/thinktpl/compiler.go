package thinktpl

import (
	"fmt"
	"strings"
)

// Compiler 把 ThinkPHP 模板源码编译成 html/template 源码。
//
// 它维护一个作用域栈：{volist id="vo"} 之后，{$vo.name} 要编译成
// get $vo "name"（取模板变量），而不是 get . "vo.name"（取根数据）。
// 这个区分是整件事的关键——不做作用域跟踪，循环里的变量会全部取不到。
type Compiler struct {
	out    strings.Builder
	scopes []map[string]string // TP 变量名 → Go 模板表达式
	tag    string              // 当前标签名，用于闭合校验
	stack  []frame
	err    error
}

type frame struct {
	name  string
	scope map[string]string
}

// Compile 编译模板源码。
//
// 进入编译前先把残留的 {block} 摊平成其默认内容：
// 父模板被单独渲染时没有子模板来覆盖，block 标签本身不该出现在输出里。
func Compile(src string) (string, error) {
	src = walkBlocks(src, func(_ string, body string) (string, bool) { return body, true })

	c := &Compiler{}
	c.scan(src)

	if c.err != nil {
		return "", c.err
	}
	if len(c.stack) > 0 {
		return "", fmt.Errorf("thinktpl: 标签 %q 未闭合", c.stack[len(c.stack)-1].name)
	}
	return c.out.String(), nil
}

// scan 逐段处理模板：纯文本原样输出，{...} 交给 handle。
func (c *Compiler) scan(src string) {
	for i := 0; i < len(src); {
		if c.err != nil {
			return
		}

		j := strings.IndexByte(src[i:], '{')
		if j < 0 {
			c.text(src[i:])
			return
		}
		if j > 0 {
			c.text(src[i : i+j])
		}
		i += j

		end := strings.IndexByte(src[i:], '}')
		if end < 0 {
			c.text(src[i:])
			return
		}

		body := src[i+1 : i+end]
		i += end + 1

		// {literal} 之后原样输出，直到 {/literal}
		if strings.EqualFold(strings.TrimSpace(body), "literal") {
			rest := src[i:]
			closing := "{/literal}"
			idx := strings.Index(strings.ToLower(rest), closing)
			if idx < 0 {
				c.text(rest)
				return
			}
			c.text(rest[:idx])
			i += idx + len(closing)
			continue
		}

		c.handle(body)
	}
}

// text 输出纯文本。html/template 的变量转义由引擎负责，文本无需处理。
func (c *Compiler) text(s string) {
	c.out.WriteString(s)
}

// emit 输出一段模板指令。
func (c *Compiler) emit(s string) { c.out.WriteString(s) }

func (c *Compiler) fail(format string, args ...any) {
	if c.err == nil {
		c.err = fmt.Errorf("thinktpl: "+format, args...)
	}
}

// handle 处理一个 {...} 片段。
func (c *Compiler) handle(body string) {
	t := strings.TrimSpace(body)
	if t == "" {
		return
	}

	switch {
	case strings.HasPrefix(t, "//"), strings.HasPrefix(t, "/*"):
		return // 注释

	case strings.HasPrefix(t, "$"):
		c.compileVar(t[1:])

	case strings.HasPrefix(t, ":"):
		c.compileFunc(t[1:])

	case strings.HasPrefix(t, "/"):
		c.closeTag(strings.TrimSpace(t[1:]))

	default:
		c.openTag(body) // 传原始内容，未知标签要原样写回（含空格）
	}
}

// ── 变量与函数 ──────────────────────────────────────────────────────

// compileVar 编译 {$var|filter='x'}。
func (c *Compiler) compileVar(expr string) {
	parts := splitPipe(expr)
	if len(parts) == 0 {
		return
	}

	cur := c.valueExpr(strings.TrimSpace(parts[0]))
	for _, f := range parts[1:] {
		call := compileFilter(strings.TrimSpace(f))
		if call == "" {
			continue
		}
		cur = cur + " | " + call
	}
	c.emit("{{" + cur + "}}")
}

// compileFunc 编译 {:func(a, $b)}。
func (c *Compiler) compileFunc(expr string) {
	name, args, err := parseCall(expr)
	if err != nil {
		c.fail("%v", err)
		return
	}

	compiled := make([]string, 0, len(args))
	for _, a := range args {
		// 参数必须自带括号：`date "Y-m-d" get . "t"` 会把 get 当成第二个参数
		compiled = append(compiled, wrapExpr(c.argExpr(a)))
	}

	if len(compiled) == 0 {
		c.emit("{{" + name + "}}")
		return
	}
	c.emit("{{" + name + " " + strings.Join(compiled, " ") + "}}")
}

// argExpr 把函数实参转成 Go 模板表达式。
func (c *Compiler) argExpr(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return `""`
	}

	// 字符串字面量：单引号转双引号
	if (raw[0] == '\'' && raw[len(raw)-1] == '\'') || (raw[0] == '"' && raw[len(raw)-1] == '"') {
		inner := raw[1 : len(raw)-1]
		inner = strings.ReplaceAll(inner, `\`, `\\`)
		inner = strings.ReplaceAll(inner, `"`, `\"`)
		return `"` + inner + `"`
	}

	// 变量
	if strings.HasPrefix(raw, "$") {
		return c.valueExpr(raw[1:])
	}

	// 数字 / 布尔 / 其他标识符
	return raw
}

// valueExpr 把一个 TP 变量路径转成 Go 模板表达式。
//
//	$user.name  → get . "user.name"     （根数据）
//	$vo.name    → get $vo "name"        （循环变量）
func (c *Compiler) valueExpr(path string) string {
	path = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(path), "$"))
	if path == "" {
		return `""`
	}

	segs := strings.Split(path, ".")
	head := segs[0]

	if v, ok := c.lookup(head); ok {
		if len(segs) == 1 {
			return v
		}
		root := v
		if !strings.HasPrefix(v, "$") {
			root = "(" + v + ")"
		}
		return fmt.Sprintf("get %s %q", root, strings.Join(segs[1:], "."))
	}

	return fmt.Sprintf("get . %q", path)
}

func (c *Compiler) lookup(name string) (string, bool) {
	for i := len(c.scopes) - 1; i >= 0; i-- {
		if v, ok := c.scopes[i][name]; ok {
			return v, true
		}
	}
	return "", false
}

func (c *Compiler) pushScope() {
	c.scopes = append(c.scopes, map[string]string{})
}

func (c *Compiler) popScope() {
	if len(c.scopes) > 0 {
		c.scopes = c.scopes[:len(c.scopes)-1]
	}
}

func (c *Compiler) bind(name, expr string) {
	if len(c.scopes) == 0 {
		c.pushScope()
	}
	c.scopes[len(c.scopes)-1][name] = expr
}

// compileFilter 把 TP 过滤器转成 Go 模板函数调用。
//
//	default='x' → dflt "x"
//	md5         → md5
func compileFilter(f string) string {
	name := f
	args := ""

	if i := strings.IndexByte(f, '='); i >= 0 {
		name = strings.TrimSpace(f[:i])
		raw := strings.TrimSpace(f[i+1:])
		raw = strings.Trim(raw, `'"`)
		raw = strings.ReplaceAll(raw, `"`, `\"`)
		args = `"` + raw + `"`
	}

	switch name {
	case "", "raw":
		if name == "raw" {
			return "raw"
		}
		return ""
	case "default":
		return "dflt " + defaultIfEmpty(args)
	case "date":
		return "date " + defaultIfEmpty(args)
	}

	if args == "" {
		return name
	}
	return name + " " + args
}

func defaultIfEmpty(args string) string {
	if args == "" {
		return `""`
	}
	return args
}

// wrapExpr 在需要时给表达式加括号。
//
// Go 模板是前缀调用，`f a b` 的参数边界靠空格判断；
// 嵌套调用必须写成 `f (g x)`，否则会被当成 f 的多个参数。
func wrapExpr(e string) string {
	e = strings.TrimSpace(e)
	if e == "" {
		return e
	}
	if strings.HasPrefix(e, "(") && strings.HasSuffix(e, ")") {
		return e
	}
	if strings.ContainsAny(e, " \t") {
		return "(" + e + ")"
	}
	return e
}

// splitPipe 按竖线拆分过滤器链，忽略引号内的竖线。
func splitPipe(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune

	for _, r := range s {
		switch {
		case quote != 0:
			cur.WriteRune(r)
			if r == quote {
				quote = 0
			}
		case r == '\'' || r == '"':
			quote = r
			cur.WriteRune(r)
		case r == '|':
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	out = append(out, cur.String())
	return out
}
