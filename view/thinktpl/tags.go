package thinktpl

import (
	"fmt"
	"strings"
)

// knownTags 是框架认识的标签名。
//
// 不在表里的 `{...}` 一律原样输出——CSS 的 `body { font: ... }` 与 JS 的
// `function () { ... }` 都会命中这个分支。ThinkPHP 也是同样的处理方式。
var knownTags = map[string]bool{
	"volist": true, "foreach": true, "if": true, "elseif": true, "else": true,
	"eq": true, "neq": true, "gt": true, "lt": true, "egt": true, "elt": true,
	"empty": true, "notempty": true, "include": true, "literal": true,
	"switch": true, "case": true, "default": true,
	"block": true, "extend": true, "for": true,
}

// openTag 处理开始标签。body 是原始内容（未 trim），未知标签需原样写回。
func (c *Compiler) openTag(body string) {
	name, attrs := parseTag(strings.TrimSpace(body))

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
	case "eq", "neq", "gt", "lt", "egt", "elt":
		c.tagCompare(strings.ToLower(name), attrs)
	case "empty", "notempty":
		c.tagEmpty(strings.ToLower(name), attrs)
	case "include":
		c.tagInclude(attrs)
	case "switch", "case", "default":
		c.fail("{switch} 尚未支持")
	case "for":
		c.tagFor(attrs)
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
}

// tagVolist 编译 {volist name="list" id="vo" key="i"}。
func (c *Compiler) tagVolist(attrs map[string]string) {
	name := attrs["name"]
	if name == "" {
		c.fail("{volist} 缺少 name 属性")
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

	c.emit("{{range $__idx, $" + id + " := " + c.valueExpr(name) + "}}")
	// ThinkPHP 的 volist 序号从 1 开始
	c.emit("{{$" + key + " := add1 $__idx}}")

	c.pushScope()
	c.bind(id, "$"+id)
	c.bind(key, "$"+key)
	c.stack = append(c.stack, frame{name: "volist"})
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
	right := c.argExpr(value)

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
