package thinktpl

import (
	"fmt"
	"strconv"
	"strings"
)

// knownTags 是框架认识的标签名。
//
// 不在表里的 `{...}` 一律原样输出——CSS 的 `body { font: ... }` 与 JS 的
// `function () { ... }` 都会命中这个分支。ThinkPHP 也是同样的处理方式。
var knownTags = map[string]bool{
	"volist": true, "foreach": true, "if": true, "elseif": true, "else": true,
	"eq": true, "neq": true, "gt": true, "lt": true, "egt": true, "elt": true,
	"heq": true, "nheq": true,
	"in": true, "notin": true, "between": true, "notbetween": true,
	"empty": true, "notempty": true,
	"present": true, "notpresent": true, "defined": true, "notdefined": true,
	"include": true, "literal": true,
	"switch": true, "case": true, "default": true,
	"block": true, "extend": true, "for": true,
	"url": true, "token": true,
}

// openTag 处理开始标签。body 是原始内容（未 trim），未知标签需原样写回。
func (c *Compiler) openTag(body string) {
	name, attrs := parseTag(strings.TrimSpace(body))

	// 自定义标签库优先于内置表：注册期已保证不与内置标签重名，
	// 能查到的都是库里的标签。
	if def, ok := c.libTag(name); ok {
		c.tagLibTag(name, def, attrs)
		return
	}

	if !knownTags[strings.ToLower(name)] {
		// 不是模板标签（多半是 CSS/JS），原样写回
		c.emit("{" + body + "}")
		return
	}

	switch strings.ToLower(name) {
	case "volist":
		c.tagVolist(attrs)
	case "foreach":
		c.tagForeach(body)
	case "if":
		c.tagIf(attrs)
	case "elseif":
		c.tagElseIf(attrs)
	case "else":
		c.emit("{{else}}")
	case "eq", "neq", "gt", "lt", "egt", "elt", "heq", "nheq":
		c.tagCompare(strings.ToLower(name), attrs)
	case "in", "notin":
		c.tagIn(strings.ToLower(name), attrs)
	case "between", "notbetween":
		c.tagBetween(strings.ToLower(name), attrs)
	case "empty", "notempty":
		c.tagEmpty(strings.ToLower(name), attrs)
	case "present", "notpresent":
		c.tagPresent(strings.ToLower(name), attrs)
	case "defined", "notdefined":
		c.tagDefined(strings.ToLower(name), attrs)
	case "include":
		c.tagInclude(attrs)
	case "switch", "case", "default":
		c.fail("{switch} 尚未支持")
	case "for":
		c.tagFor(attrs)
	case "url":
		c.tagURL(body)
	case "token":
		c.tagToken(attrs)
	case "block", "extend":
		c.fail("标签 {%s} 尚未支持", name)
	default:
		c.fail("未知标签 {%s}", name)
	}
}

// closeTag 处理结束标签。
func (c *Compiler) closeTag(name string) {
	name = strings.ToLower(name)

	if len(c.stack) == 0 {
		c.fail("多余的结束标签 {/%s}", name)
		return
	}

	top := c.stack[len(c.stack)-1]
	if top.name != name {
		c.fail("标签不匹配：{%s} 被 {/%s} 关闭", top.name, name)
		return
	}

	c.stack = c.stack[:len(c.stack)-1]
	c.popScope()
	c.emit("{{end}}")
	if top.extraEnd {
		c.emit("{{end}}")
	}
}

// volistKnownAttrs 是 {volist} 认识的属性。不在表里的属性直接报错——
// ThinkPHP 有 offset/length/mod/empty 这些属性，静默忽略会让模板
// 「看起来正常、数据却不对」，是最难查的一类问题。
var volistKnownAttrs = map[string]bool{
	"name": true, "id": true, "key": true,
	"offset": true, "length": true, "mod": true, "empty": true,
}

// tagVolist 编译 {volist name="list" id="vo" key="i"}。
//
// 支持 ThinkPHP 的可选属性：
//
//	offset="1"     跳过前 N 条（从 0 计）
//	length="5"     最多取 N 条
//	empty="暂无"   列表为空时输出的内容（代替整个循环体）
//
// mod 属性（每 N 条做点别的）语义与 empty 强耦合，实际项目极少使用，
// 这里显式报错而不是静默忽略。
func (c *Compiler) tagVolist(attrs map[string]string) {
	name := attrs["name"]
	if name == "" {
		c.fail("{volist} 缺少 name 属性")
		return
	}
	for k := range attrs {
		if !volistKnownAttrs[strings.ToLower(k)] {
			c.fail("{volist} 不支持属性 %q（支持 name/id/key/offset/length/empty）", k)
			return
		}
	}
	if attrs["mod"] != "" {
		c.fail("{volist} 的 mod 属性未支持（需与 empty 配合，语义复杂）；请用 {if} 判断 $key")
		return
	}

	id := attrs["id"]
	if id == "" {
		id = "vo"
	}
	key := attrs["key"]
	if key == "" {
		key = "i"
	}

	src := wrapExpr(c.valueExpr(name))
	offset := attrOr(attrs, "offset", "")
	length := attrOr(attrs, "length", "")
	emptyText := attrs["empty"]

	hasOffset := offset != "" && offset != "0"
	hasLength := length != ""

	// offset / length 编译成切片：html/template 的 range 只认可迭代值，
	// 没有 skip/take，所以在进入 range 之前先裁剪。
	// slice 的第三参数越界会 panic，交给 funcs.go 里的 slice 函数做 clamp。
	// 变量参数必须包进括号：裸 `get . "o"` 里的 get 会被当成零参函数，
	// 编译能通过但渲染必然失败，报错还难懂。
	switch {
	case hasOffset && hasLength:
		src = fmt.Sprintf("slice %s %s (add %s %s)",
			src, c.argExprExpr(offset), c.argExprExpr(offset), c.argExprExpr(length))
	case hasLength:
		src = fmt.Sprintf("slice %s 0 %s", src, c.argExprExpr(length))
	case hasOffset:
		src = fmt.Sprintf("slice %s %s (len %s)", src, c.argExprExpr(offset), src)
	}

	// empty：先判空，再进循环。
	// TP 支持 empty="$msg"（变量）与 empty="暂无数据"（字面量）。
	if emptyText != "" {
		c.emit("{{if is_empty " + wrapExpr(src) + "}}")
		if strings.HasPrefix(strings.TrimSpace(emptyText), "$") {
			c.emit("{{" + c.valueExpr(strings.TrimSpace(emptyText)[1:]) + "}}")
		} else {
			c.emit(emptyText)
		}
		c.emit("{{else}}")
	}

	c.emit("{{range $__idx, $" + id + " := " + wrapExpr(src) + "}}")
	// ThinkPHP 的 volist 序号从 1 开始
	c.emit("{{$" + key + " := add1 $__idx}}")

	c.pushScope()
	c.bind(id, "$"+id)
	c.bind(key, "$"+key)
	c.stack = append(c.stack, frame{name: "volist", extraEnd: emptyText != ""})
}

// tagFor 编译 {for start="1" end="10" name="i" step="1"}。
//
// 对应 PHP 的 for ($i = $start; $i < $end; $i += $step)。
// html/template 没有 for，用 seq 生成序列再 range。
func (c *Compiler) tagFor(attrs map[string]string) {
	name := attrs["name"]
	if name == "" {
		name = "i"
	}

	start := c.numberExpr(attrOr(attrs, "start", "1"))
	end := c.numberExpr(attrOr(attrs, "end", "0"))
	step := c.numberExpr(attrOr(attrs, "step", "1"))

	cmp := strings.ToLower(attrOr(attrs, "comparison", "lt"))
	switch cmp {
	case "lt", "elt", "gt", "egt":
	default:
		// 未知比较符不静默兜底，否则循环次数会莫名其妙
		c.fail("{for} 的 comparison 只支持 lt/elt/gt/egt，收到 %q", cmp)
		return
	}

	expr := fmt.Sprintf("seq %s %s %s %q", wrapExpr(start), wrapExpr(end), wrapExpr(step), cmp)

	c.emit("{{range $" + name + " := (" + expr + ")}}")
	c.pushScope()
	c.bind(name, "$"+name)
	c.stack = append(c.stack, frame{name: "for"})
}

// numberExpr 把属性值转成数值表达式：字面量原样，$var 走取值。
func (c *Compiler) numberExpr(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "0"
	}
	if strings.HasPrefix(raw, "$") {
		return c.valueExpr(raw)
	}
	return raw
}

// argExprExpr 在 numberExpr 之上补参数级包装：
// 变量表达式（如 get . "o"）含空格，作为函数实参必须加括号——
// 否则 get 会被当成零参函数，编译通过但渲染必然失败。
func (c *Compiler) argExprExpr(raw string) string {
	return wrapExpr(c.numberExpr(raw))
}

// attrOr 取属性值，缺失时用默认值。
func attrOr(attrs map[string]string, key, def string) string {
	if v, ok := attrs[key]; ok && v != "" {
		return v
	}
	return def
}

// tagForeach 编译 {foreach $list as $key=>$vo}。
func (c *Compiler) tagForeach(body string) {
	inner := strings.TrimSpace(body[len("foreach"):])
	lower := strings.ToLower(inner)

	idx := strings.Index(lower, " as ")
	if idx < 0 {
		c.fail("{foreach} 语法应为 {foreach $list as $vo}")
		return
	}

	src := strings.TrimSpace(inner[:idx])
	target := strings.TrimSpace(inner[idx+4:])

	c.pushScope()

	var kVar, vVar string
	if i := strings.Index(target, "=>"); i >= 0 {
		kVar = strings.TrimSpace(target[:i])
		vVar = strings.TrimSpace(target[i+2:])
	} else {
		vVar = target
	}

	vName := strings.TrimPrefix(vVar, "$")
	kName := strings.TrimPrefix(kVar, "$")

	if kName != "" {
		c.emit("{{range $" + kName + ", $" + vName + " := " + c.valueExpr(src) + "}}")
		c.bind(kName, "$"+kName)
	} else {
		c.emit("{{range $__idx, $" + vName + " := " + c.valueExpr(src) + "}}")
		c.bind("i", "$__idx")
	}
	c.bind(vName, "$"+vName)

	c.stack = append(c.stack, frame{name: "foreach"})
}

// tagIf 编译 {if condition="$a gt 1"}。
func (c *Compiler) tagIf(attrs map[string]string) {
	cond := attrs["condition"]
	if cond == "" {
		c.fail("{if} 缺少 condition 属性")
		return
	}

	expr, err := compileCond(cond, c)
	if err != nil {
		c.fail("%v", err)
		return
	}

	c.emit("{{if " + expr + "}}")
	c.pushScope()
	c.stack = append(c.stack, frame{name: "if"})
}

// tagElseIf 编译 {elseif condition="..." /}。
func (c *Compiler) tagElseIf(attrs map[string]string) {
	cond := attrs["condition"]
	if cond == "" {
		c.fail("{elseif} 缺少 condition 属性")
		return
	}

	expr, err := compileCond(cond, c)
	if err != nil {
		c.fail("%v", err)
		return
	}
	c.emit("{{else if " + expr + "}}")
}

// tagCompare 编译 {eq name="x" value="1"} 这类比较标签。
//
// eq/neq 按字符串比较（宽松），gt/lt/egt/elt 按数值比较。
func (c *Compiler) tagCompare(op string, attrs map[string]string) {
	name := attrs["name"]
	value := attrs["value"]
	if name == "" || value == "" {
		c.fail("{%s} 需要 name 与 value 属性", op)
		return
	}

	left := c.valueExpr(name)
	right := c.heqExpr(value)

	var cond string
	switch op {
	case "eq":
		cond = fmt.Sprintf("eq (str %s) (str %s)", wrapExpr(left), wrapExpr(right))
	case "neq":
		cond = fmt.Sprintf("ne (str %s) (str %s)", wrapExpr(left), wrapExpr(right))
	case "gt":
		cond = fmt.Sprintf("gt (num %s) (num %s)", wrapExpr(left), wrapExpr(right))
	case "lt":
		cond = fmt.Sprintf("lt (num %s) (num %s)", wrapExpr(left), wrapExpr(right))
	case "egt":
		cond = fmt.Sprintf("ge (num %s) (num %s)", wrapExpr(left), wrapExpr(right))
	case "elt":
		cond = fmt.Sprintf("le (num %s) (num %s)", wrapExpr(left), wrapExpr(right))
	case "heq":
		// heq 是「严格相等」：类型与值都相同才算。与 eq 的差别主要在
		// 1 与 "1" —— eq 认为相同，heq 认为不同。
		cond = fmt.Sprintf("str_eq %s %s", wrapExpr(left), wrapExpr(right))
	case "nheq":
		cond = fmt.Sprintf("not (str_eq %s %s)", wrapExpr(left), wrapExpr(right))
	}

	c.emit("{{if " + cond + "}}")
	c.pushScope()
	c.stack = append(c.stack, frame{name: op})
}

// tagEmpty 编译 {empty name="x"} / {notempty name="x"}。
func (c *Compiler) tagEmpty(op string, attrs map[string]string) {
	name := attrs["name"]
	if name == "" {
		c.fail("{%s} 缺少 name 属性", op)
		return
	}

	expr := c.valueExpr(name)
	if op == "empty" {
		c.emit("{{if is_empty " + wrapExpr(expr) + "}}")
	} else {
		c.emit("{{if not (is_empty " + wrapExpr(expr) + ")}}")
	}

	c.pushScope()
	c.stack = append(c.stack, frame{name: op})
}

// tagInclude 编译 {include file="public/header" /}。
func (c *Compiler) tagInclude(attrs map[string]string) {
	file := attrs["file"]
	if file == "" {
		c.fail("{include} 缺少 file 属性")
		return
	}
	c.emit(`{{template "` + file + `" .}}`)
}

// ── 标签解析 ────────────────────────────────────────────────────────

// tagURL 实现 {url} 标签：按命名路由生成地址。
//
//	{url name="post.read"}
//	{url name="post.read" id="$post.id" tab="info"}
//
// name 之外的属性全部作为路由参数：`$` 开头是变量（编译期取值），
// 其余一律是字符串字面量。未在路由里用掉的参数会拼成查询串
// （与 rise.URL 的行为一致）。
//
// 编译产物形如 {{url "post.read" "id" $post.id "tab" "info"}}；
// 路由生成走注入的 builder（funcs.go），未注入时渲染为空串。
func (c *Compiler) tagURL(body string) {
	_, attrs := parseTag(strings.TrimSpace(body))

	rawName := attrs["name"]
	if rawName == "" {
		c.fail("{url} 缺少 name 属性（路由名）")
		return
	}
	if strings.HasPrefix(rawName, "$") {
		// 动态路由名意味着路由表在运行期才能确定，编译期的
		// 「路由名拼错」检查全被绕开，静默空串会让链接消失得
		// 无声无息——TP 的 {url: $var} 也极少见，不支持更稳。
		c.fail("{url} 的 name 必须是字面量，不支持变量 %q", rawName)
		return
	}

	args := make([]string, 0, len(attrs)*2)
	args = append(args, strconv.Quote(rawName))

	for k, v := range attrs {
		if k == "name" {
			continue
		}

		args = append(args, strconv.Quote(k))

		if strings.HasPrefix(v, "$") {
			// 变量参数：走作用域解析（循环变量 / 根数据都支持）。
			// valueExpr 对复合路径产出 get 调用，Go 模板里函数作为
			// 实参必须带括号，否则裸 get 会被当零参调用报错。
			args = append(args, "("+c.valueExpr(v[1:])+")")
			continue
		}
		// 其余一律字符串字面量。不做 argExpr 的「裸词当标识符」
		// 分支——URL 参数写 tab=info 的人想要的是字符串 "info"，
		// 编译成未定义标识符只会得到一个模板解析错误。
		args = append(args, strconv.Quote(v))
	}

	c.emit("{{url " + strings.Join(args, " ") + "}}")
}

// tagToken 实现 {token} 标签：输出 CSRF 隐藏域（对应 TP 的 {token}）。
//
//	{token}
//	→ <input type="hidden" name="__token__" value="a1b2...">
//
// 令牌值从模板数据顶层键 __token__ 取——由 c.View 自动注入
// （csrf.Token(c)），handler 不需要手动传。数据里没有这个键时
// 整个输入框都不输出，而不是渲染一个空 value 的输入框：
// 空令牌提交必被拒，与其让用户提交失败，不如让「忘了过 csrf
// 中间件 / 用了裸 Render」的问题在页面上一眼可见。
func (c *Compiler) tagToken(attrs map[string]string) {
	if len(attrs) > 0 {
		c.fail("{token} 不接受属性（字段名固定为 __token__，与 csrf 包一致）")
		return
	}

	// 令牌取自数据顶层键：Go 模板里 {{.__token__}} 对 map 数据
	// 按 key "__token__" 取值（裸 {{__token__}} 会被当成函数名，
	// 解析直接报错）。html/template 会对 value 做属性转义，
	// 令牌是 hex 串，转义后原样不变。
	c.emit(`{{if .__token__}}<input type="hidden" name="__token__" value="{{.__token__}}">{{end}}`)
}

// tagLibTag 编译自定义标签库的自闭合标签（闭合标签走 scanLibTag 整块路径，
// 到不了这里；闭合标签被写成 {name /} 形式时在这里报错）。
func (c *Compiler) tagLibTag(name string, def Tag, attrs map[string]string) {
	if def.Close {
		c.fail("{%s} 是闭合标签，需要 {%s}...{/%s} 包住内容", name, name, name)
		return
	}

	if err := validateLibAttrs(strings.ToLower(name), attrs, def.Attrs); err != nil {
		c.fail("%v", err)
		return
	}

	out, err := def.Handler(&Runner{c: c}, attrs, "")
	if err != nil {
		c.fail("标签 {%s} 编译失败: %v", name, err)
		return
	}

	c.emit(out)
}

// parseTag 拆出标签名与属性。
func parseTag(body string) (string, map[string]string) {
	body = strings.TrimSpace(body)
	body = strings.TrimSuffix(strings.TrimSpace(body), "/")

	i := strings.IndexAny(body, " \t\r\n")
	if i < 0 {
		return body, nil
	}
	return body[:i], parseAttrs(body[i:])
}

// parseAttrs 解析 k="v" / k='v' / k=v 形式的属性。
func parseAttrs(s string) map[string]string {
	out := map[string]string{}
	i := 0

	for i < len(s) {
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		if i >= len(s) {
			break
		}

		start := i
		for i < len(s) && s[i] != '=' && !isSpace(s[i]) {
			i++
		}
		key := s[start:i]
		if key == "" {
			break
		}

		for i < len(s) && isSpace(s[i]) {
			i++
		}
		if i >= len(s) || s[i] != '=' {
			out[key] = ""
			continue
		}
		i++ // 跳过 =

		for i < len(s) && isSpace(s[i]) {
			i++
		}
		if i >= len(s) {
			out[key] = ""
			break
		}

		if s[i] == '"' || s[i] == '\'' {
			q := s[i]
			i++
			start := i
			for i < len(s) && s[i] != q {
				i++
			}
			out[key] = s[start:i]
			if i < len(s) {
				i++
			}
			continue
		}

		start = i
		for i < len(s) && !isSpace(s[i]) {
			i++
		}
		out[key] = s[start:i]
	}
	return out
}

func isSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

// tagIn 实现 {in name="status" value="1,2,3"} / {notin}。
//
// value 可以是逗号分隔的字面量，也可以是一个变量：
//
//	{in name="status" value="1,2,3"}..{/in}
//	{in name="status" value="$allowed"}..{/in}
//
// 判定走 is_in，按字符串形式比较——与 TP 一致，
// 因为模板里 value 常写字面量，而数据可能是 int。
func (c *Compiler) tagIn(op string, attrs map[string]string) {
	name := attrs["name"]
	value := attrs["value"]
	if name == "" || value == "" {
		c.fail("{%s} 需要 name 与 value 属性", op)
		return
	}

	left := c.valueExpr(name)
	right := c.listArgsExpr(value)

	cond := fmt.Sprintf("is_in %s %s", wrapExpr(left), right)
	if op == "notin" {
		cond = "not (" + cond + ")"
	}

	c.emit("{{if " + cond + "}}")
	c.pushScope()
	c.stack = append(c.stack, frame{name: op})
}

// tagBetween 实现 {between name="age" value="18,60"} / {notbetween}。
//
// 区间为闭区间（含端点），与 TP 一致。value 必须恰好两段，
// 多一段少一段都报错——「写错了但能跑」比直接报错更耗调试时间。
func (c *Compiler) tagBetween(op string, attrs map[string]string) {
	name := attrs["name"]
	value := attrs["value"]
	if name == "" || value == "" {
		c.fail("{%s} 需要 name 与 value 属性", op)
		return
	}

	bounds := splitList(value)
	if len(bounds) != 2 {
		c.fail("{%s} 的 value 需要两个值（如 \"18,60\"），实际 %d 个", op, len(bounds))
		return
	}

	left := c.valueExpr(name)
	low := c.scalarExpr(bounds[0])
	high := c.scalarExpr(bounds[1])

	cond := fmt.Sprintf("is_between %s %s %s",
		wrapExpr(left), wrapExpr(low), wrapExpr(high))
	if op == "notbetween" {
		cond = "not (" + cond + ")"
	}

	c.emit("{{if " + cond + "}}")
	c.pushScope()
	c.stack = append(c.stack, frame{name: op})
}

// tagPresent 实现 {present name="x"} / {notpresent}。
//
// present 要求「有值且非空字符串」，与 TP 定义一致。
func (c *Compiler) tagPresent(op string, attrs map[string]string) {
	name := attrs["name"]
	if name == "" {
		c.fail("{%s} 缺少 name 属性", op)
		return
	}

	expr := fmt.Sprintf("is_present %s", wrapExpr(c.valueExpr(name)))
	if op == "notpresent" {
		expr = "not (" + expr + ")"
	}

	c.emit("{{if " + expr + "}}")
	c.pushScope()
	c.stack = append(c.stack, frame{name: op})
}

// tagDefined 实现 {defined name="x"} / {notdefined}。
//
// defined 只问「有没有值」，不管值是否为空——
// 0、空串、空切片都算「有」。
func (c *Compiler) tagDefined(op string, attrs map[string]string) {
	name := attrs["name"]
	if name == "" {
		c.fail("{%s} 缺少 name 属性", op)
		return
	}

	expr := fmt.Sprintf("is_defined %s", wrapExpr(c.valueExpr(name)))
	if op == "notdefined" {
		expr = "not (" + expr + ")"
	}

	c.emit("{{if " + expr + "}}")
	c.pushScope()
	c.stack = append(c.stack, frame{name: op})
}

// splitList 按逗号切分并去掉空白。
func splitList(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// listExpr 把标签属性值转成「列表或标量」表达式。
//
// 与 argExpr 的差别：argExpr 面对裸词 `1,2,3` 会当成 Go 表达式
// （结果是 unexpected "," 的解析错误），而标签的 value 属性
// 里这种写法恰恰是最常见的——它是字面量列表，不是表达式。
//
// 规则：
//   - 以 $ 开头       → 变量，取出来（运行时可能是切片或标量）
//   - 含逗号          → 字面量列表，切成 []string{"a","b"}
//   - 数字/true/false → 原样（Go 能直接理解）
//   - 其他裸词        → 字符串字面量（"x" 而不是函数调用 x）
//
// 最后一条是关键：模板里 value="male" 的本意是字符串，
// 交给 Go 会被当成未定义的函数，编译就失败。
func (c *Compiler) scalarExpr(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return `""`
	}
	if strings.HasPrefix(raw, "$") {
		return c.valueExpr(raw)
	}
	if isGoLiteral(raw) {
		return raw
	}
	// 裸词当字符串：模板里写 value="18" 的本意是数字 18（isGoLiteral 已处理），
	// 写 value="male" 的本意是字符串 "male"，交给 Go 会当成未定义函数。
	return quoteGo(raw)
}

// listArgsExpr 把标签属性值转成「空格分隔的多个参数」，用于 is_in。
func (c *Compiler) listArgsExpr(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return `""`
	}
	if strings.HasPrefix(raw, "$") {
		return wrapExpr(c.valueExpr(raw))
	}

	items := splitList(raw)
	if len(items) == 0 {
		return `""`
	}

	var b strings.Builder
	for i, it := range items {
		if i > 0 {
			b.WriteString(" ")
		}
		b.WriteString(quoteGo(it))
	}
	return b.String()
}

// heqExpr 处理 heq 的 value：字面量优先，$ 开头才是变量。
func (c *Compiler) heqExpr(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return `""`
	}
	if strings.HasPrefix(raw, "$") {
		return c.valueExpr(raw)
	}
	if isGoLiteral(raw) {
		return raw
	}
	// 裸词当字符串：heq 是「严格相等」，两边类型要一致，
	// value="x" 明显想比的是字符串 "x"
	return quoteGo(raw)
}

// isGoLiteral 判断是否是 Go 能直接理解的数字/布尔字面量。
func isGoLiteral(s string) bool {
	if s == "" {
		return false
	}
	switch s {
	case "true", "false", "nil":
		return true
	}
	// 数字：允许负号与小数点
	i := 0
	if s[0] == '-' || s[0] == '+' {
		i = 1
	}
	if i >= len(s) {
		return false
	}
	seenDot := false
	for ; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
		case c == '.' && !seenDot:
			seenDot = true
		default:
			return false
		}
	}
	return true
}

// quoteGo 生成 Go 字符串字面量。
func quoteGo(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}
