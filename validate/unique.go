package validate

import (
	"fmt"
	"sync"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/internal/token"
)

// 本文件承担三件事：
//
//  1. 需要外部依赖的规则（unique 要查库）
//  2. 自定义规则注册（Extend）
//  3. 与请求/上下文有关的规则（token）
//
// 与 rules.go 的纯函数规则分开：纯函数好测、无副作用；需要 IO 的规则
// 一旦和它们混在一起，单测就得准备数据库。

// Registrar 由需要外部依赖的规则实现。Validator 在 Check 前调用。
//
// 拆出来的理由：ruleSet 的函数签名是纯函数（value, args, data）→ bool，
// 而 unique 需要「连哪个库、查哪张表」。用接口而不是给所有规则都加 context 参数，
// 是为了让 90% 的规则保持零依赖。
type Registrar interface {
	// SetDB 注入数据库连接（可能为 nil，表示未配置）。
	SetDB(conn db.Conn)
}

// UseDB 给验证器注入数据库连接，启用 unique 规则。
//
//	v := validate.New(rules).UseDB(conn)
//	// 或从 Context：c.Validate() 已自动注入
//
// 未注入时 unique 规则会返回明确的错误，而不是静默通过——
// 「去重检查被悄悄跳过」比直接报错危险得多。
func (v *Validator) UseDB(conn db.Conn) *Validator {
	v.db = conn
	return v
}

// Extend 注册自定义规则（对应 ThinkPHP 的 Validate::extend）。
//
//	validate.Extend("phone", func(v any, _ []string, _ map[string]any) bool {
//	    return regexp.MustCompile(`^1[3-9]\d{9}$`).MatchString(fmt.Sprint(v))
//	})
//
// 注册是全局的，应在 main / init 里完成。重复注册同名规则会覆盖。
func Extend(name string, fn ruleFunc) {
	extMu.Lock()
	defer extMu.Unlock()
	customRules[name] = fn
}

// ExtendMessage 为自定义规则设置默认提示语。
func ExtendMessage(name, msg string) {
	extMu.Lock()
	defer extMu.Unlock()
	customMessages[name] = msg
}

var (
	extMu          sync.RWMutex
	customRules    = map[string]ruleFunc{}
	customMessages = map[string]string{}
)

// lookupRule 按优先级查找规则：自定义 → 内置。
func lookupRule(name string) (ruleFunc, bool) {
	extMu.RLock()
	fn, ok := customRules[name]
	extMu.RUnlock()
	if ok {
		return fn, true
	}
	fn, ok = ruleSet[name]
	return fn, ok
}

// lookupMessage 查找默认提示语，同样自定义优先。
func lookupMessage(name string) (string, bool) {
	extMu.RLock()
	msg, ok := customMessages[name]
	extMu.RUnlock()
	if ok {
		return msg, true
	}
	msg, ok = defaultMessages[name]
	return msg, ok
}

// UseToken 给验证器注入 CSRF 令牌的期望值，启用 token 规则。
//
//	v := validate.New(rules).UseToken(csrf.Token(c))
//	// 或从 Context：c.Validate() 检测到数据里有 __token__ 字段时自动注入
//
// 未注入时 token 规则返回明确错误，而不是静默通过——与 UseDB 同理，
// 「CSRF 校验被悄悄跳过」比直接报错危险得多。
func (v *Validator) UseToken(expected string) *Validator {
	v.token = expected
	return v
}

// checkToken 实现 token 规则（TP 的 checkToken）。
//
// 与 csrf.Middleware 的分工：中间件是全站兜底（漏一处不防护），
// 验证器规则用于 TP 式的按表单校验（不用中间件时的主防线）。
// 两者比较的都是同一个会话令牌，令牌在会话内稳定，连用不冲突。
//
// 校验通过后不自动轮换：轮换会让「先验证器后中间件」或并开多
// 标签页的场景拿到失效基准；需要轮换（登录等）在 handler 里显式
// 调 csrf.Refresh。
func (v *Validator) checkToken(field string, value any) error {
	if v.token == "" {
		return fmt.Errorf("validate: token 规则未注入期望令牌，请调用 UseToken() 或通过 c.Validate()")
	}

	got := ""
	if s, ok := value.(string); ok {
		got = s
	} else if value != nil {
		got = fmt.Sprint(value)
	}

	if !token.Equal(v.token, got) {
		return &ValidationError{
			Field:   field,
			Rule:    "token",
			Message: v.message(field, "token", nil),
		}
	}
	return nil
}

// ── unique：查库去重 ───────────────────────────────────────────────────

// checkUnique 实现 unique 规则。
//
// TP 语法：unique:table,field,except,exceptField
//
//	unique:user,email               email 在 user 表唯一
//	unique:user,email,3             ... 且排除 id=3（编辑场景）
//	unique:user,email,3,id          同上，显式指定排除字段
//
// 与 TP 的差异：TP 未指定 field 时用当前字段名，这里保持一致。
//
// 已知边界（与 TP 相同）：这是「检查-写入」两步，并发下存在竞态窗口——
// 规则通过只代表查询那一刻没有重复。强一致场景必须在表上建唯一索引
// 兜底（写入被 DB 拒绝时把唯一冲突转成友好提示），本规则适合做前置
// 体验层校验，不适合作为唯一性的最终防线。
func (v *Validator) checkUnique(field string, value any, args []string, data map[string]any) error {
	if len(args) == 0 || args[0] == "" {
		return fmt.Errorf("validate: unique 规则需要表名（unique:table,field）")
	}
	if v.db == nil {
		return fmt.Errorf("validate: unique 规则未注入数据库连接，请调用 UseDB() 或通过 c.Validate()")
	}

	table := args[0]
	column := field
	if len(args) > 1 && args[1] != "" {
		column = args[1]
	}

	q := db.Table(v.db, table).Where(column, value)

	// 排除自身：编辑时不把自己当成重复
	if len(args) > 2 && args[2] != "" {
		excludeField := "id"
		if len(args) > 3 && args[3] != "" {
			excludeField = args[3]
		}
		q = q.Where(excludeField, "<>", args[2])
	}

	n, err := q.Count()
	if err != nil {
		return fmt.Errorf("validate: unique 查询失败: %w", err)
	}
	if n > 0 {
		return &ValidationError{
			Field:   field,
			Rule:    "unique",
			Message: v.message(field, "unique", args),
		}
	}
	return nil
}
