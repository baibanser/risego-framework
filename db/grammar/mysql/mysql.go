// Package mysql 提供 MySQL 方言。
//
// 它的存在是为了**证明 db.Grammar 这层抽象是诚实的**：
// 只有一个实现的接口往往会长成那个实现的形状，写第二个实现才能暴露漏出来的假设。
//
// Experimental（ADR-1）：本方言只作用于 SQL 生成层（ToSQL 与单元测试）。
// 运行时执行层（App.DB、事务、连接池）仅接入 PostgreSQL，不能通过配置
// 切换；本包尚未在真实 MySQL 上跑过集成测试，API 与行为可能在没有通知
// 的情况下变更。
package mysql

import (
	"strconv"
	"strings"

	"github.com/baibanser/risego-framework/db"
)

// Grammar 实现 db.Grammar。
type Grammar struct{}

var _ db.Grammar = Grammar{}

// Name 返回方言名。
func (Grammar) Name() string { return "mysql" }

// QuoteIdent 用反引号引用标识符。
func (Grammar) QuoteIdent(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || name == "*" {
		return name
	}
	// 别名要先判断：`COUNT(*) as cnt` 同时命中 "(" 与 " as "，
	// 若先走 "(" 分支会漏掉别名的引用。
	if i := strings.Index(strings.ToLower(name), " as "); i > 0 {
		expr := strings.TrimSpace(name[:i])
		return Grammar{}.QuoteIdent(expr) + " AS " + quoteAlias(strings.TrimSpace(name[i+4:]))
	}
	// 字段表达式（JSON 路径、函数）原样透传
	if strings.Contains(name, "->") || strings.Contains(name, "(") {
		return name
	}
	// 纯数字是字面量（如子查询里的 SELECT 1）
	if isNumericLiteral(name) {
		return name
	}
	if strings.Contains(name, ".") {
		parts := strings.SplitN(name, ".", 2)
		return Grammar{}.QuoteIdent(parts[0]) + "." + Grammar{}.QuoteIdent(parts[1])
	}
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

// quoteAlias 用反引号引用别名；已带反引号的视为已处理。
func quoteAlias(s string) string {
	if strings.HasPrefix(s, "`") && strings.HasSuffix(s, "`") && len(s) > 1 {
		return s
	}
	return "`" + strings.ReplaceAll(s, "`", "``") + "`"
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

// Placeholder MySQL 用问号占位，序号无意义。
func (Grammar) Placeholder(int) string { return "?" }

// Pagination 使用 MySQL 的 LIMIT offset, count 形式。
func (Grammar) Pagination(limit, offset int) string {
	if limit > 0 {
		if offset > 0 {
			return " LIMIT " + strconv.Itoa(offset) + ", " + strconv.Itoa(limit)
		}
		return " LIMIT " + strconv.Itoa(limit)
	}
	if offset > 0 {
		// 只有 OFFSET 没有 LIMIT 时，MySQL 需要一个足够大的行数上限
		return " LIMIT " + strconv.Itoa(offset) + ", 18446744073709551615"
	}
	return ""
}

// InsertReturning MySQL 不支持 RETURNING，改用 LastInsertID。
func (Grammar) InsertReturning(string) (string, bool) { return "", false }

// TimeRange 用 CURDATE / YEARWEEK / DATE_FORMAT 表达时间范围。
func (Grammar) TimeRange(quotedField string, rule db.TimeRule) (string, []any, bool) {
	switch rule {
	case db.TimeToday:
		return quotedField + " >= CURDATE() AND " + quotedField + " < CURDATE() + INTERVAL 1 DAY", nil, true
	case db.TimeYesterday:
		return quotedField + " >= CURDATE() - INTERVAL 1 DAY AND " + quotedField + " < CURDATE()", nil, true
	case db.TimeWeek:
		return "YEARWEEK(" + quotedField + ", 1) = YEARWEEK(CURDATE(), 1)", nil, true
	case db.TimeMonth:
		return "DATE_FORMAT(" + quotedField + ", '%Y-%m') = DATE_FORMAT(CURDATE(), '%Y-%m')", nil, true
	case db.TimeYear:
		return "YEAR(" + quotedField + ") = YEAR(CURDATE())", nil, true
	}
	return "", nil, false
}
