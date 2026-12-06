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
	stack  []frame             // 未闭合的标签，用于校验配对
	libs   map[string]Tag      // 自定义标签库：小写标签名 → 定义
	err    error
}

type frame struct {
	name string
	// extraEnd 表示这个标签除了自身的一个 {{end}} 之外，
	// 还需要额外补一个——{volist empty="..."} 会多包一层 {{if}}。
	extraEnd bool
}

// Compile 编译模板源码。libs 是可选的自定义标签库（见 taglib.go）。
//
// 进入编译前先把残留的 {block} 摊平成其默认内容：
// 父模板被单独渲染时没有子模板来覆盖，block 标签本身不该出现在输出里。
func Compile(src string, libs ...TagLib) (string, error) {
	src = walkBlocks(src, func(_ string, body string) (string, bool) { return body, true })

	table, err := libTable(libs)
	if err != nil {
		return "", err
	}

	c := &Compiler{libs: table}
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

		// {switch} 必须先知道所有 {case} 才能生成 if-else 链，
		// 不能像 if/volist 那样流式处理。这里预读整块，跳过扫描位置。
		name, _ := parseTag(strings.TrimSpace(body))
		if strings.EqualFold(name, "switch") {
			i = c.scanSwitch(src, i, body)
			continue
		}

		// 自定义闭合标签同理：处理函数需要整段内部源码，
		// 流式扫描拿不到，先截块再交给处理函数。
		if def, ok := c.libTag(name); ok && def.Close {
			i = c.scanLibTag(src, i, body, name)
			continue
		}

		c.handle(body)
	}
}

// scanSwitch 处理 {switch}...{/switch}，返回整块之后的位置。
func (c *Compiler) scanSwitch(src string, from int, body string) int {
	_, attrs := parseTag(strings.TrimSpace(body))

	inner, next, ok := extractBlock(src, from, "switch")
	if !ok {
		c.fail("{switch} 缺少对应的 {/switch}")
		return len(src)
	}

	c.compileSwitch(attrs, inner)
	return next
}

// scanLibTag 处理自定义闭合标签：截取整块内部源码交给处理函数，
// 返回整块之后的位置。与 {switch} 一样走「预读整块」路径，
// 所以这里不需要压栈——闭合标签已被整块消费。
func (c *Compiler) scanLibTag(src string, from int, body, name string) int {
	key := strings.ToLower(name)
	def := c.libs[key]

	_, attrs := parseTag(strings.TrimSpace(body))

	// 闭合标签写成自闭合形式（{panel /}）：截块前先点破，
	// 比「缺少对应的 {/panel}」更直接。
	if def.Close && strings.HasSuffix(strings.TrimSpace(body), "/") {
		c.fail("{%s} 是闭合标签，需要 {%s}...{/%s} 包住内容", key, key, key)
		return len(src)
	}

	if err := validateLibAttrs(key, attrs, def.Attrs); err != nil {
		c.fail("%v", err)
		return len(src)
	}

	inner, next, ok := extractBlock(src, from, key)
	if !ok {
		c.fail("{%s} 缺少对应的 {/%s}", key, key)
		return len(src)
	}

	out, err := def.Handler(&Runner{c: c}, attrs, inner)
	if err != nil {
		c.fail("标签 {%s} 编译失败: %v", key, err)
		return len(src)
	}

	c.emit(out)
	return next
}

// libTag 按名字查自定义标签定义（大小写不敏感）。
func (c *Compiler) libTag(name string) (Tag, bool) {
	if len(c.libs) == 0 {
		return Tag{}, false
	}
	def, ok := c.libs[strings.ToLower(name)]
	return def, ok
}

// extractBlock 从 from 开始找匹配的 {/name}，返回块内内容与块后偏移。
// 同名标签支持嵌套（深度计数）。
func extractBlock(src string, from int, name string) (inner string, next int, ok bool) {
	depth := 1
	i := from

	for i < len(src) {
		j := strings.IndexByte(src[i:], '{')
		if j < 0 {
			return "", len(src), false
		}
		i += j

		end := strings.IndexByte(src[i:], '}')
		if end < 0 {
			return "", len(src), false
		}

		tag := splitTagName(strings.ToLower(strings.TrimSpace(src[i+1 : i+end])))
		switch tag {
		case name:
			depth++
		case "/" + name:
			depth--
			if depth == 0 {
				return src[from:i], i + end + 1, true
			}
		}
		i += end + 1
	}
	return "", len(src), false
}

// splitTagName 取标签名（去掉属性部分）。
func splitTagName(s string) string {
	if i := strings.IndexAny(s, " \t\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}

// compileSwitch 把 {switch} 编译成 if / else if / else 链。
//
// html/template 没有 switch，只能摊平成分支。
// 比较用 str 做宽松转换：{case value="1"} 要能匹配数字 1。
func (c *Compiler) compileSwitch(attrs map[string]string, inner string) {
	raw := strings.TrimSpace(attrs["name"])
	if raw == "" {
		c.fail("{switch} 缺少 name 属性")
		return
	}
	subject := c.valueExpr(strings.TrimPrefix(raw, "$"))

	type branch struct {
		value string
		body  string
	}

	var branches []branch
	var def string
	hasDefault := false

	i := 0
	for i < len(inner) {
		j := strings.IndexByte(inner[i:], '{')
		if j < 0 {
			if strings.TrimSpace(inner[i:]) != "" && len(branches) == 0 {
				c.fail("{switch} 里的内容必须包在 {case} 中")
				return
			}
			break
		}
		i += j

		end := strings.IndexByte(inner[i:], '}')
		if end < 0 {
			break
		}

		rawBody := inner[i+1 : i+end]
		selfClose := strings.HasSuffix(strings.TrimSpace(rawBody), "/")
		name, cattrs := parseTag(strings.TrimSpace(rawBody))
		after := i + end + 1

		switch strings.ToLower(name) {
		case "case":
			if selfClose {
				branches = append(branches, branch{value: cattrs["value"]})
				i = after
				continue
			}

			endIdx := findCaseEnd(inner, after)
			if endIdx < 0 {
				c.fail("{case} 缺少 {/case}")
				return
			}
			branches = append(branches, branch{
				value: cattrs["value"],
				body:  inner[after:endIdx],
			})
			i = endIdx + len("{/case}")

		case "default":
			hasDefault = true
			def = inner[after:]
			i = len(inner)

		default:
			i = after
		}
	}

	if len(branches) == 0 && !hasDefault {
		return // 空 switch，什么也不输出
	}

	for i, b := range branches {
		cond := fmt.Sprintf("eq (str %s) %q", wrapExpr(subject), b.value)
		if i == 0 {
			c.emit("{{if " + cond + "}}")
		} else {
			c.emit("{{else if " + cond + "}}")
		}
		c.compileInner(b.body)
	}

	if hasDefault {
		if len(branches) == 0 {
			c.emit("{{if true}}") // 只有 default：无条件输出
		} else {
			c.emit("{{else}}")
		}
		c.compileInner(def)
	}
	c.emit("{{end}}")
}

// findCaseEnd 找与当前 {case} 配对的 {/case}。
//
// 不能直接用 strings.Index：case 里可能嵌套 {switch}，而内层 switch 的
// {/case} 会先被找到，导致外层 case 被提前截断。这里用深度计数跳过内层块。
func findCaseEnd(inner string, from int) int {
	depth := 0
	i := from

	for i < len(inner) {
		j := strings.IndexByte(inner[i:], '{')
		if j < 0 {
			return -1
		}
		i += j

		end := strings.IndexByte(inner[i:], '}')
		if end < 0 {
			return -1
		}

		tag := splitTagName(strings.ToLower(strings.TrimSpace(inner[i+1 : i+end])))
		switch tag {
		case "switch":
			depth++
		case "/switch":
			if depth > 0 {
				depth--
			}
		case "/case":
			if depth == 0 {
				return i
			}
		}
		i += end + 1
	}
	return -1
}

// compileInner 在「子作用域」里编译一段片段，输出追加到当前缓冲区。
//
// 作用域必须复制而不是共享：{case} 里绑定的循环变量不该泄漏到兄弟分支。
func (c *Compiler) compileInner(src string) {
	sub := &Compiler{scopes: append([]map[string]string(nil), c.scopes...), libs: c.libs}
	sub.scan(src)

	if sub.err != nil {
		c.err = sub.err
		return
	}
	if len(sub.stack) > 0 {
		c.fail("标签 {%s} 未闭合", sub.stack[len(sub.stack)-1].name)
		return
	}
	c.out.WriteString(sub.out.String())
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
//
// 路径不合法时返回 "" 并记录编译错误——**绝不静默生成一个取值必然为空的表达式**。
// 早期的实现把不认识的路径原样塞进 get，导致 `{$a + $b}`、`{$x ? 'y' : 'z'}`、
// `{$Think.get.id}` 全部编译成功但渲染为空，是最难排查的一类缺陷。
func (c *Compiler) valueExpr(path string) string {
	path = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(path), "$"))
	if path == "" {
		return `""`
	}

	if reason := invalidPathReason(path); reason != "" {
		c.fail("变量表达式 %q %s（模板语法不支持，应为 $a.b 形式）", path, reason)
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

// invalidPathReason 检查变量路径是否合法，不合法时返回原因。
//
// 合法的路径只有「标识符 + 点 + 标识符」这一段序列：
//
//	user  /  user.name  /  list.0.title
//
// 其余一律拒绝，因为它们要么是 TP 里有效的表达式（三元、算术），要么是
// 本引擎不支持的系统变量（$Think / $Request），继续往下传只会得到空输出。
func invalidPathReason(path string) string {
	if strings.ContainsAny(path, " \t\r\n") {
		return "含空格，可能是未支持的表达式（三元 / 算术 / 字符串拼接）"
	}
	// 注意：连字符 '-' 不在拒绝列表里——`{$data.user-name}` 是合法的字段名，
	// 而减法 `{$a-$b}` 会被下面的「路径段非法字符」检查拦住（因为 '-' 后面跟 $）。
	if i := strings.IndexAny(path, "?*+/%&|!=<>(),'\":;[]{}$@#~^`\\"); i >= 0 {
		return fmt.Sprintf("含未支持的字符 %q，可能是未支持的运算符", path[i])
	}
	for _, seg := range strings.Split(path, ".") {
		if seg == "" {
			return "含空路径段（连续的 . 或结尾的 .）"
		}
		for _, r := range seg {
			if !isAlphaRune(r) && !isDigit(r) && r != '_' && r != '-' {
				return fmt.Sprintf("含非法字符 %q", r)
			}
		}
	}
	switch strings.ToLower(strings.Split(path, ".")[0]) {
	case "think", "request", "server", "env", "session", "cookie":
		// $Think.get.id / $Request.param.id 这类系统变量需要访问请求上下文，
		// 而这里只有根数据；继续编译只会取到空值。
		return fmt.Sprintf("是系统变量（$%s.*），本引擎不支持；请在控制器里取好再 Assign", strings.Split(path, ".")[0])
	}
	return ""
}

func isDigit(r rune) bool { return r >= '0' && r <= '9' }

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

// isAlphaRune 判断是否为 ASCII 字母。
//
// 变量名只允许 ASCII：TP 模板里的字段名来自 PHP 数组键与对象属性，
// 放开 Unicode 会让「看起来像标识符」的字符（全角字母等）混进来，
// 反而制造难以察觉的拼写错误。
func isAlphaRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
}
