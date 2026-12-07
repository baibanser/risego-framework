package db

import (
	"strconv"
	"strings"
)

// TimeRule 是 WhereTime 支持的时间范围。
type TimeRule string

// 支持的时间范围。都以数据库时区的 now() 为基准，生成半开区间（能用上索引）。
const (
	TimeToday     TimeRule = "today"     // 今天 00:00 至明日 00:00
	TimeYesterday TimeRule = "yesterday" // 昨日 00:00 至今日 00:00
	TimeWeek      TimeRule = "week"      // 本周一 00:00 起 7 天
	TimeMonth     TimeRule = "month"     // 本月 1 日 00:00 起
	TimeYear      TimeRule = "year"      // 今年 1 月 1 日 00:00 起
)

// Grammar 收敛所有数据库方言差异。
//
// 查询构造器只产生「结构与参数」，具体怎么引用标识符、怎么占位、怎么分页、
// 怎么表达时间范围，全部交给 Grammar。
//
// 方言边界（ADR-1）：PostgreSQL 是内置默认，也是运行时唯一接入执行层
// （App.DB、事务、连接池、集成测试）的方言。MySQL（db/grammar/mysql）只存在
// 于 SQL 生成层——保留第二个实现是为了让这层抽象保持诚实（只有一个实现的
// 接口会长成那个实现的形状），它未接入运行时、未在真实库验证，也不能通过
// 配置切换。
type Grammar interface {
	// Name 返回方言名，用于日志与调试。
	Name() string

	// QuoteIdent 引用标识符（表名、字段名、别名）。
	QuoteIdent(name string) string

	// Placeholder 返回第 index 个占位符（从 1 开始）。
	// PostgreSQL 用 $1；MySQL 用 ?，index 被忽略。
	Placeholder(index int) string

	// Pagination 返回分页子句（含前导空格），空串表示不分页。
	Pagination(limit, offset int) string

	// InsertReturning 返回插入语句的尾巴与是否需要用查询通道读取返回行。
	// PostgreSQL 返回 (` RETURNING "id"`, true)；MySQL 返回 ("", false)，
	// 后者改用 LastInsertID。
	InsertReturning(pk string) (suffix string, useQuery bool)

	// TimeRange 把时间规则编译成一个布尔条件表达式（不含外层括号）。
	TimeRange(quotedField string, rule TimeRule) (cond string, args []any, ok bool)
}

// GrammarProvider 由驱动实现，用于告诉查询构造器该用哪种方言。
//
// 没有实现该接口的连接（例如测试用 mock）退回 DefaultGrammar。
type GrammarProvider interface {
	Grammar() Grammar
}

// DefaultGrammar 是 PostgreSQL 方言——本框架的首选数据库。
var DefaultGrammar Grammar = pgGrammar{}

func grammarOf(c Conn) Grammar {
	if p, ok := c.(GrammarProvider); ok {
		if g := p.Grammar(); g != nil {
			return g
		}
	}
	return DefaultGrammar
}

// ── PostgreSQL（内置默认方言）──────────────────────────────────────────

type pgGrammar struct{}

func (pgGrammar) Name() string { return "pgsql" }

func (pgGrammar) QuoteIdent(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || name == "*" {
		return name
	}
	// 函数/JSON 表达式：别名（AS xxx）仍需加引号，表达式主体原样透传。
	// 判断别名要在 "(" 检查之前——`COUNT(*) as cnt` 两者都命中。
	if i := indexAlias(name); i > 0 {
		expr := strings.TrimSpace(name[:i])
		alias := strings.TrimSpace(name[i+len(" as "):])
		return pgGrammar{}.QuoteIdent(expr) + " AS " + quoteAlias(alias)
	}
	if strings.Contains(name, "->") || strings.Contains(name, "(") {
		return name
	}
	// 纯数字是字面量（如子查询里的 SELECT 1），加引号会变成「列名 1」
	if isNumericLiteral(name) {
		return name
	}
	if strings.Contains(name, ".") {
		parts := strings.SplitN(name, ".", 2)
		return pgGrammar{}.QuoteIdent(parts[0]) + "." + pgGrammar{}.QuoteIdent(parts[1])
	}
	return quoteAlias(name)
}

// quoteAlias 引用一个别名；已带双引号的视为已处理，原样返回。
func quoteAlias(s string) string {
	if strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`) && len(s) > 1 {
		return s
	}
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// isNumericLiteral 判断是否为纯数字（可带小数/负号）。
func isNumericLiteral(s string) bool {
	if s == "" {
		return false
	}
	seenDigit := false
	for i, r := range s {
		switch {
		case r >= '0' && r <= '9':
			seenDigit = true
		case r == '.' || (r == '-' && i == 0):
		default:
			return false
		}
	}
	return seenDigit
}

// indexAlias 返回别名关键字 " as " 的位置（大小写不敏感），没有则返回 -1。
func indexAlias(s string) int {
	lower := strings.ToLower(s)
	if i := strings.Index(lower, " as "); i > 0 {
		return i
	}
	return -1
}

func (pgGrammar) Placeholder(index int) string { return "$" + strconv.Itoa(index) }

func (pgGrammar) Pagination(limit, offset int) string {
	var b strings.Builder
	if limit > 0 {
		b.WriteString(" LIMIT ")
		b.WriteString(strconv.Itoa(limit))
	}
	if offset > 0 {
		b.WriteString(" OFFSET ")
		b.WriteString(strconv.Itoa(offset))
	}
	return b.String()
}

func (pgGrammar) InsertReturning(pk string) (string, bool) {
	if pk == "" {
		return "", false
	}
	return " RETURNING " + pgGrammar{}.QuoteIdent(pk), true
}

func (g pgGrammar) TimeRange(quotedField string, rule TimeRule) (string, []any, bool) {
	switch rule {
	case TimeToday:
		return quotedField + " >= date_trunc('day', now()) AND " +
			quotedField + " < date_trunc('day', now()) + interval '1 day'", nil, true
	case TimeYesterday:
		return quotedField + " >= date_trunc('day', now()) - interval '1 day' AND " +
			quotedField + " < date_trunc('day', now())", nil, true
	case TimeWeek:
		return quotedField + " >= date_trunc('week', now()) AND " +
			quotedField + " < date_trunc('week', now()) + interval '1 week'", nil, true
	case TimeMonth:
		return quotedField + " >= date_trunc('month', now()) AND " +
			quotedField + " < date_trunc('month', now()) + interval '1 month'", nil, true
	case TimeYear:
		return quotedField + " >= date_trunc('year', now()) AND " +
			quotedField + " < date_trunc('year', now()) + interval '1 year'", nil, true
	}
	return "", nil, false
}
