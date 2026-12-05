package thinktpl

import (
	"fmt"
	"strings"
)

// 条件表达式编译：ThinkPHP 的中缀写法 → Go 模板的前缀函数调用。
//
//	$age gt 18 and $vip
//	  → and (gt (get . "age") 18) (get . "vip")
//
// 支持：$var / 数字 / 字符串 / true|false / not ! / and or / 比较运算符 / 括号。

type condTok struct {
	kind string // num / str / var / ident / op / lparen / rparen / eof
	val  string
}

type condParser struct {
	toks []condTok
	pos  int
	c    *Compiler
}

// compileCond 编译条件表达式。
func compileCond(src string, c *Compiler) (string, error) {
	toks, err := lexCond(src)
	if err != nil {
		return "", err
	}

	p := &condParser{toks: toks, c: c}
	out, err := p.parseOr()
	if err != nil {
		return "", err
	}
	if p.peek().kind != "eof" {
		return "", fmt.Errorf("条件表达式无法解析：%q（在 %q 附近）", src, p.peek().val)
	}
	return out, nil
}

func (p *condParser) peek() condTok {
	if p.pos >= len(p.toks) {
		return condTok{kind: "eof"}
	}
	return p.toks[p.pos]
}

func (p *condParser) next() condTok {
	t := p.peek()
	p.pos++
	return t
}

// parseOr 处理 or / ||
func (p *condParser) parseOr() (string, error) {
	left, err := p.parseAnd()
	if err != nil {
		return "", err
	}

	for {
		t := p.peek()
		if t.kind == "ident" && strings.EqualFold(t.val, "or") {
			p.next()
		} else if t.kind == "op" && t.val == "||" {
			p.next()
		} else {
			return left, nil
		}

		right, err := p.parseAnd()
		if err != nil {
			return "", err
		}
		left = "or (" + left + ") (" + right + ")"
	}
}

// parseAnd 处理 and / &&
func (p *condParser) parseAnd() (string, error) {
	left, err := p.parseCompare()
	if err != nil {
		return "", err
	}

	for {
		t := p.peek()
		if t.kind == "ident" && strings.EqualFold(t.val, "and") {
			p.next()
		} else if t.kind == "op" && t.val == "&&" {
			p.next()
		} else {
			return left, nil
		}

		right, err := p.parseCompare()
		if err != nil {
			return "", err
		}
		left = "and (" + left + ") (" + right + ")"
	}
}

// parseCompare 处理 ==、gt、eq 等比较。
func (p *condParser) parseCompare() (string, error) {
	left, err := p.parseUnary()
	if err != nil {
		return "", err
	}

	t := p.peek()
	fn := ""

	switch {
	case t.kind == "op":
		switch t.val {
		case "==", "===":
			fn = "eq"
		case "!=", "!==":
			fn = "ne"
		case ">":
			fn = "gt"
		case ">=":
			fn = "ge"
		case "<":
			fn = "lt"
		case "<=":
			fn = "le"
		}
	case t.kind == "ident":
		switch strings.ToLower(t.val) {
		case "eq":
			fn = "eq"
		case "neq", "ne":
			fn = "ne"
		case "gt":
			fn = "gt"
		case "egt", "ge":
			fn = "ge"
		case "lt":
			fn = "lt"
		case "elt", "le":
			fn = "le"
		}
	}

	if fn == "" {
		return left, nil
	}
	p.next()

	right, err := p.parseUnary()
	if err != nil {
		return "", err
	}

	// 数字比较用 num 归一到 float64；相等判断用 str 宽松比较
	if fn == "eq" || fn == "ne" {
		return fmt.Sprintf("%s (str %s) (str %s)", fn, wrapExpr(left), wrapExpr(right)), nil
	}
	return fmt.Sprintf("%s (num %s) (num %s)", fn, wrapExpr(left), wrapExpr(right)), nil
}

// parseUnary 处理 not / !
func (p *condParser) parseUnary() (string, error) {
	t := p.peek()

	if (t.kind == "ident" && strings.EqualFold(t.val, "not")) || (t.kind == "op" && t.val == "!") {
		p.next()
		inner, err := p.parseUnary()
		if err != nil {
			return "", err
		}
		return "not (" + inner + ")", nil
	}
	return p.parsePrimary()
}

// parsePrimary 处理括号、字面量与变量。
func (p *condParser) parsePrimary() (string, error) {
	t := p.next()

	switch t.kind {
	case "lparen":
		inner, err := p.parseOr()
		if err != nil {
			return "", err
		}
		if p.peek().kind != "rparen" {
			return "", fmt.Errorf("条件表达式缺少右括号")
		}
		p.next()
		return "(" + inner + ")", nil

	case "num":
		return t.val, nil

	case "str":
		inner := strings.ReplaceAll(t.val, `\`, `\\`)
		inner = strings.ReplaceAll(inner, `"`, `\"`)
		return `"` + inner + `"`, nil

	case "var":
		return p.c.valueExpr(t.val), nil

	case "ident":
		switch strings.ToLower(t.val) {
		case "true", "false":
			return strings.ToLower(t.val), nil
		}
		// 裸标识符当作根数据字段，便于 condition="status"
		return p.c.valueExpr(t.val), nil
	}

	return "", fmt.Errorf("条件表达式遇到意外符号 %q", t.val)
}

// lexCond 把条件串切成 token。
func lexCond(src string) ([]condTok, error) {
	var toks []condTok
	i := 0

	for i < len(src) {
		ch := src[i]

		if isSpace(ch) {
			i++
			continue
		}

		// 字符串
		if ch == '\'' || ch == '"' {
			q := ch
			i++
			start := i
			for i < len(src) && src[i] != q {
				i++
			}
			if i >= len(src) {
				return nil, fmt.Errorf("条件表达式字符串未闭合")
			}
			toks = append(toks, condTok{kind: "str", val: src[start:i]})
			i++
			continue
		}

		// 变量
		if ch == '$' {
			start := i
			i++
			for i < len(src) && (isAlnum(src[i]) || src[i] == '.' || src[i] == '_') {
				i++
			}
			toks = append(toks, condTok{kind: "var", val: src[start:i]})
			continue
		}

		// 数字
		if ch >= '0' && ch <= '9' {
			start := i
			for i < len(src) && (src[i] >= '0' && src[i] <= '9' || src[i] == '.') {
				i++
			}
			toks = append(toks, condTok{kind: "num", val: src[start:i]})
			continue
		}

		// 括号
		if ch == '(' || ch == ')' {
			kind := "lparen"
			if ch == ')' {
				kind = "rparen"
			}
			toks = append(toks, condTok{kind: kind, val: string(ch)})
			i++
			continue
		}

		// 运算符
		if i+1 < len(src) {
			two := src[i : i+2]
			switch two {
			case "==", "!=", ">=", "<=", "&&", "||", "=>":
				toks = append(toks, condTok{kind: "op", val: two})
				i += 2
				continue
			}
		}
		switch ch {
		case '>', '<', '!':
			toks = append(toks, condTok{kind: "op", val: string(ch)})
			i++
			continue
		}

		// 标识符（and/or/not/gt 等）
		if isAlpha(ch) || ch == '_' {
			start := i
			for i < len(src) && (isAlnum(src[i]) || src[i] == '_') {
				i++
			}
			toks = append(toks, condTok{kind: "ident", val: src[start:i]})
			continue
		}

		return nil, fmt.Errorf("条件表达式含无法识别的字符 %q", string(ch))
	}

	toks = append(toks, condTok{kind: "eof"})
	return toks, nil
}

func isAlpha(b byte) bool { return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' }
func isAlnum(b byte) bool { return isAlpha(b) || b >= '0' && b <= '9' }

// parseCall 解析 {:func(a, $b)} 里的函数名与实参。
func parseCall(expr string) (string, []string, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return "", nil, fmt.Errorf("空函数调用")
	}

	i := strings.IndexByte(expr, '(')
	if i < 0 {
		return expr, nil, nil // 无参：{:time}
	}

	name := strings.TrimSpace(expr[:i])
	if name == "" {
		return "", nil, fmt.Errorf("函数调用缺少函数名")
	}

	inner := strings.TrimSpace(expr[i+1:])
	if !strings.HasSuffix(inner, ")") {
		return "", nil, fmt.Errorf("函数调用缺少右括号：%q", expr)
	}
	inner = strings.TrimSpace(inner[:len(inner)-1])

	return name, splitArgs(inner), nil
}

// splitArgs 按逗号拆分实参，忽略引号内的逗号。
func splitArgs(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}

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
		case r == ',':
			out = append(out, strings.TrimSpace(cur.String()))
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	if strings.TrimSpace(cur.String()) != "" {
		out = append(out, strings.TrimSpace(cur.String()))
	}
	return out
}
