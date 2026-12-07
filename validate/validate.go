// Package validate 是数据验证器（对应 ThinkPHP 的 validate）。
//
//	v := validate.New(map[string]any{
//	    "name": "require|max:25",
//	    "age":  "require|integer|between:1,120",
//	    "email": []string{"require", "email"},
//	})
//
//	if err := v.Check(c.All()); err != nil {
//	    return nil, rise.Abort(422, err.Error())
//	}
//
// 规则沿用 TP 的竖线语法；含正则的规则建议用切片形式，避免把 | 误当分隔符。
//
// 已知取舍：规则串在每次 Check 时解析（不缓存），这是保住 TP 规则写法
// 直觉的代价。验证不在请求热路径，解析成本可忽略；若单请求验证上百
// 字段，可改用切片形式 []string{"require", "max:25"}，切片解析更便宜。
package validate

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/baibanser/risego-framework/db"
)

// Rules 是「字段 → 规则」表。规则可以是 "a|b:c" 字符串，也可以是 []string。
type Rules map[string]any

// Validator 持有规则、消息、字段别名与场景。
type Validator struct {
	rules    Rules
	messages map[string]string
	labels   map[string]string
	scenes   map[string][]string

	// db 用于 unique 规则；未注入时该规则会明确报错。
	db db.Conn

	// token 是 CSRF 令牌的期望值，用于 token 规则；未注入时该规则会明确报错。
	token string
}

// New 创建验证器。
func New(rules Rules) *Validator {
	return &Validator{
		rules:    rules,
		messages: map[string]string{},
		labels:   map[string]string{},
		scenes:   map[string][]string{},
	}
}

// Message 覆盖提示语。key 支持 "字段.规则" 或 "规则" 两种粒度。
//
//	v.Message("name.require", "请填写用户名")
//	v.Message("max", "长度超限")
func (v *Validator) Message(key, msg string) *Validator {
	v.messages[key] = msg
	return v
}

// Label 设置字段的中文名，用于提示语里的 {field}。
func (v *Validator) Label(field, label string) *Validator {
	v.labels[field] = label
	return v
}

// Scene 注册场景（对应 TP 的 $scene）。
//
//	v.Scene("edit", "name", "email")
//	v.Check(data, "edit")   // 只校验 name、email
func (v *Validator) Scene(name string, fields ...string) *Validator {
	v.scenes[name] = fields
	return v
}

// ValidationError 是一条校验失败的详细信息。
type ValidationError struct {
	Field   string
	Rule    string
	Message string
}

// Error 返回带字段别名的提示语，例如「用户名不能为空」。
func (e *ValidationError) Error() string { return e.Message }

// Check 按规则校验数据，返回第一条错误（与 TP 行为一致）。
func (v *Validator) Check(data map[string]any, scene ...string) error {
	fields := v.fields(scene...)

	for _, field := range fields {
		raw, ok := v.rules[field]
		if !ok {
			continue
		}

		value, exists := data[field]
		if !exists {
			value = nil
		}

		for _, item := range toRuleList(raw) {
			name, args := splitRule(item)

			// 非 require 的规则在值为空时跳过（与 TP 一致）。
			// 例外：requireIf / requireWith 本身就是「空值判定」，
			// 如果在空值时被跳过，它们永远不会生效。
			if !keepsEmptyValue(name) && isEmpty(value) {
				continue
			}

			// unique 需要查库，token 需要会话基准值，都不走纯函数表
			if name == "unique" {
				if err := v.checkUnique(field, value, args, data); err != nil {
					return err
				}
				continue
			}
			if name == "token" {
				if err := v.checkToken(field, value); err != nil {
					return err
				}
				continue
			}

			fn, ok := lookupRule(name)
			if !ok {
				return &ValidationError{
					Field:   field,
					Rule:    name,
					Message: fmt.Sprintf("validate: unknown rule %q", name),
				}
			}
			if fn(value, args, data) {
				continue
			}

			return &ValidationError{
				Field:   field,
				Rule:    name,
				Message: v.message(field, name, args),
			}
		}
	}
	return nil
}

// CheckAll 校验并返回全部错误（批量场景用）。
func (v *Validator) CheckAll(data map[string]any, scene ...string) []*ValidationError {
	var out []*ValidationError
	for _, field := range v.fields(scene...) {
		raw, ok := v.rules[field]
		if !ok {
			continue
		}
		value := data[field]

		for _, item := range toRuleList(raw) {
			name, args := splitRule(item)
			if !keepsEmptyValue(name) && isEmpty(value) {
				continue
			}
			if name == "unique" {
				if err := v.checkUnique(field, value, args, data); err != nil {
					var ve *ValidationError
					if errors.As(err, &ve) {
						out = append(out, ve)
					} else {
						// 配置/依赖错误（未注入 DB 等）必须冒泡，不能被当成校验失败吞掉
						out = append(out, &ValidationError{
							Field: field, Rule: "unique", Message: err.Error(),
						})
					}
				}
				continue
			}
			if name == "token" {
				if err := v.checkToken(field, value); err != nil {
					var ve *ValidationError
					if errors.As(err, &ve) {
						out = append(out, ve)
					} else {
						out = append(out, &ValidationError{
							Field: field, Rule: "token", Message: err.Error(),
						})
					}
				}
				continue
			}
			fn, ok := lookupRule(name)
			if !ok {
				continue
			}
			if !fn(value, args, data) {
				out = append(out, &ValidationError{
					Field:   field,
					Rule:    name,
					Message: v.message(field, name, args),
				})
			}
		}
	}
	return out
}

// keepsEmptyValue 判断该规则在值为空时仍需执行。
//
// 大部分规则（max、email…）在空值时应跳过——「没填就不用校验格式」；
// 但这几条规则本身就是为了处理空值，跳过等于失效。
func keepsEmptyValue(rule string) bool {
	switch rule {
	case "require", "accepted", "requireIf", "requireWith",
		// 空令牌必须判负而不是跳过——「没带令牌」就是 CSRF 失败本身
		"token":
		return true
	}
	return false
}

func (v *Validator) fields(scene ...string) []string {
	if len(scene) > 0 {
		if fields, ok := v.scenes[scene[0]]; ok {
			return fields
		}
	}

	out := make([]string, 0, len(v.rules))
	for f := range v.rules {
		out = append(out, f)
	}
	// 保持稳定顺序，便于错误可复现
	sort.Strings(out)
	return out
}

func (v *Validator) message(field, rule string, args []string) string {
	if m, ok := v.messages[field+"."+rule]; ok {
		return expand(m, v.label(field), args)
	}
	if m, ok := v.messages[rule]; ok {
		return expand(m, v.label(field), args)
	}
	if m, ok := lookupMessage(rule); ok {
		return expand(m, v.label(field), args)
	}
	return expand("{field}格式不正确", v.label(field), args)
}

func (v *Validator) label(field string) string {
	if l, ok := v.labels[field]; ok {
		return l
	}
	return field
}

// expand 替换消息里的占位符：{field}、{arg}、{arg1}、{arg2}…
func expand(msg, field string, args []string) string {
	msg = strings.ReplaceAll(msg, "{field}", field)
	if len(args) > 0 {
		msg = strings.ReplaceAll(msg, "{arg}", args[0])
	}
	for i, a := range args {
		msg = strings.ReplaceAll(msg, fmt.Sprintf("{arg%d}", i+1), a)
	}
	return msg
}

// toRuleList 把规则值统一成字符串列表。
func toRuleList(raw any) []string {
	switch x := raw.(type) {
	case string:
		var out []string
		for _, part := range strings.Split(x, "|") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
		return out
	case []string:
		return x
	}
	return nil
}

// splitRule 拆出规则名与参数，只在第一个冒号处切分，
// 这样 regex:^a|b$ 里的竖线和冒号都不会被误伤。
func splitRule(item string) (string, []string) {
	item = strings.TrimSpace(item)
	i := strings.IndexByte(item, ':')
	if i < 0 {
		return item, nil
	}
	name := item[:i]
	raw := item[i+1:]
	if raw == "" {
		return name, nil
	}
	args := strings.Split(raw, ",")
	for j := range args {
		args[j] = strings.TrimSpace(args[j])
	}
	return name, args
}
