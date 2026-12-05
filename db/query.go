package db

import (
	"context"
	"fmt"
	"strings"
)

// Query 是查询构造器（对应 ThinkPHP 的 Db::name()）。
//
// 链式方法采用写时复制：每次调用返回新的 *Query，不会污染调用方。
// 这是与 ThinkPHP 的一处刻意偏离（TP 是原地修改），见 docs/m0-review.md。
//
// SQL 的方言差异全部交给 Grammar，本文件只负责「结构」。
type Query struct {
	conn Conn
	g    Grammar

	ctx    context.Context
	table  string
	fields []string
	wheres []Expr
	orders []string
	groups []string
	limit  int
	offset int

	// buildErr 记录链式解析阶段的错误，延迟到执行时抛出，
	// 这样 Where(...) 仍然可以链式书写而不必每步判错。
	buildErr error
}

// New 创建一个绑定到连接的查询构造器。
func New(conn Conn) *Query {
	return &Query{conn: conn, g: grammarOf(conn)}
}

// Table 创建一个指定表的查询构造器。
func Table(conn Conn, name string) *Query {
	return &Query{conn: conn, g: grammarOf(conn), table: name}
}

// Grammar 返回当前使用的方言。
func (q *Query) Grammar() Grammar { return q.grammar() }

func (q *Query) grammar() Grammar {
	if q.g != nil {
		return q.g
	}
	return DefaultGrammar
}

// Err 返回链式解析阶段累计的错误。
func (q *Query) Err() error { return q.buildErr }

func (q *Query) clone() *Query {
	n := *q
	n.fields = append([]string(nil), q.fields...)
	n.wheres = append([]Expr(nil), q.wheres...)
	n.orders = append([]string(nil), q.orders...)
	n.groups = append([]string(nil), q.groups...)
	return &n
}

// WithContext 绑定查询使用的 ctx（不设置则用 context.Background）。
func (q *Query) WithContext(ctx context.Context) *Query {
	n := q.clone()
	n.ctx = ctx
	return n
}

// Table 设置表名。
func (q *Query) Table(name string) *Query {
	n := q.clone()
	n.table = name
	return n
}

// Field 指定查询字段，可传多段或逗号分隔字符串。
func (q *Query) Field(fields ...string) *Query {
	n := q.clone()
	for _, f := range fields {
		for _, part := range strings.Split(f, ",") {
			if part = strings.TrimSpace(part); part != "" {
				n.fields = append(n.fields, part)
			}
		}
	}
	return n
}

// Where 添加 AND 条件，支持 ThinkPHP 的多形态变参。
func (q *Query) Where(field any, args ...any) *Query {
	return q.addWhere("AND", field, args...)
}

// WhereOr 添加 OR 条件。
func (q *Query) WhereOr(field any, args ...any) *Query {
	return q.addWhere("OR", field, args...)
}

// WhereGroup 用括号包裹一组条件。
//
//	q.WhereGroup(func(g *db.Cond) {
//	    g.Where("a", 1).WhereOr("b", 2)
//	})
func (q *Query) WhereGroup(fn func(*Cond)) *Query {
	c := &Cond{}
	fn(c)
	n := q.clone()
	n.wheres = append(n.wheres, Expr{Logic: "AND", Kind: KindGroup, Group: c.exprs})
	return n
}

// WhereRaw 原样 SQL 条件（仍走占位符绑定）。
func (q *Query) WhereRaw(sql string, args ...any) *Query {
	n := q.clone()
	n.wheres = append(n.wheres, Expr{Logic: "AND", Kind: KindRaw, Raw: sql, Args: args})
	return n
}

// WhereNull 添加 IS NULL 条件。
func (q *Query) WhereNull(field string) *Query {
	n := q.clone()
	n.wheres = append(n.wheres, Expr{Logic: "AND", Kind: KindNull, Field: field})
	return n
}

// WhereNotNull 添加 IS NOT NULL 条件。
func (q *Query) WhereNotNull(field string) *Query {
	n := q.clone()
	n.wheres = append(n.wheres, Expr{Logic: "AND", Kind: KindNotNull, Field: field})
	return n
}

// WhereIn 添加 IN 条件。
func (q *Query) WhereIn(field string, values any) *Query {
	return q.addWhere("AND", field, "in", values)
}

// WhereBetween 添加 BETWEEN 条件。
func (q *Query) WhereBetween(field string, from, to any) *Query {
	return q.addWhere("AND", field, "between", []any{from, to})
}

// WhereColumn 添加字段间比较条件。
func (q *Query) WhereColumn(a, op, b string) *Query {
	n := q.clone()
	n.wheres = append(n.wheres, Expr{Logic: "AND", Kind: KindColumn, Field: a, Op: op, Raw: b})
	return n
}

// WhereTime 按时间范围过滤（对应 ThinkPHP 的 whereTime）。
//
// 支持 today / yesterday / week / month / year，具体 SQL 由方言决定。
func (q *Query) WhereTime(field, rule string) *Query {
	g := q.grammar()
	cond, args, ok := g.TimeRange(g.QuoteIdent(field), TimeRule(strings.ToLower(rule)))
	if !ok {
		return q
	}
	return q.WhereRaw("("+cond+")", args...)
}

// Order 添加排序，如 "id desc"。
func (q *Query) Order(order string) *Query {
	n := q.clone()
	n.orders = append(n.orders, order)
	return n
}

// Group 添加 GROUP BY。
func (q *Query) Group(fields ...string) *Query {
	n := q.clone()
	n.groups = append(n.groups, fields...)
	return n
}

// Limit 设置条数；Limit(limit, offset) 同时设置偏移。
func (q *Query) Limit(limit int, offset ...int) *Query {
	n := q.clone()
	n.limit = limit
	if len(offset) > 0 {
		n.offset = offset[0]
	}
	return n
}

// Offset 设置偏移。
func (q *Query) Offset(offset int) *Query {
	n := q.clone()
	n.offset = offset
	return n
}

func (q *Query) addWhere(logic string, field any, args ...any) *Query {
	expr, err := parseWhere(logic, field, args...)
	n := q.clone()
	if err != nil {
		n.buildErr = err
		return n
	}
	n.wheres = append(n.wheres, expr)
	return n
}

// ToSQL 返回生成的 SQL 与绑定参数（对应 ThinkPHP 的 fetchSql）。
func (q *Query) ToSQL() (string, []any) {
	sql, args, err := q.buildSelect()
	if err != nil {
		return "", nil
	}
	return sql, args
}

func (q *Query) buildSelect() (string, []any, error) {
	if q.table == "" {
		return "", nil, fmt.Errorf("db: table not set")
	}

	g := q.grammar()
	var sb strings.Builder
	sb.WriteString("SELECT ")
	if len(q.fields) == 0 {
		sb.WriteString("*")
	} else {
		for i, f := range q.fields {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(g.QuoteIdent(f))
		}
	}
	sb.WriteString(" FROM ")
	sb.WriteString(g.QuoteIdent(q.table))

	var args []any
	if len(q.wheres) > 0 {
		sb.WriteString(" WHERE ")
		s, a := q.renderWheres(q.wheres, 0)
		sb.WriteString(s)
		args = append(args, a...)
	}
	if len(q.groups) > 0 {
		sb.WriteString(" GROUP BY ")
		for i, grp := range q.groups {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(g.QuoteIdent(grp))
		}
	}
	if len(q.orders) > 0 {
		sb.WriteString(" ORDER BY ")
		sb.WriteString(strings.Join(q.orders, ", "))
	}
	sb.WriteString(g.Pagination(q.limit, q.offset))

	return sb.String(), args, nil
}

// renderWheres 渲染条件链，start 用于续接占位符序号。
func (q *Query) renderWheres(exprs []Expr, start int) (string, []any) {
	var sb strings.Builder
	var args []any
	idx := start

	for i, e := range exprs {
		if i > 0 {
			sb.WriteString(" ")
			sb.WriteString(e.Logic)
			sb.WriteString(" ")
		}
		s, a, n := q.renderOne(e, idx)
		sb.WriteString(s)
		args = append(args, a...)
		idx = n
	}
	return sb.String(), args
}

func (q *Query) renderOne(e Expr, idx int) (string, []any, int) {
	g := q.grammar()
	ph := func() string {
		idx++
		return g.Placeholder(idx)
	}

	switch e.Kind {
	case KindGroup:
		s, a := q.renderWheres(e.Group, idx)
		return "(" + s + ")", a, idx + len(a)

	case KindRaw:
		args := append([]any(nil), e.Args...)
		return e.Raw, args, idx + len(args)

	case KindColumn:
		return g.QuoteIdent(e.Field) + " " + e.Op + " " + g.QuoteIdent(e.Raw), nil, idx

	case KindNull:
		return g.QuoteIdent(e.Field) + " IS NULL", nil, idx

	case KindNotNull:
		return g.QuoteIdent(e.Field) + " IS NOT NULL", nil, idx

	case KindIn:
		if len(e.Values) == 0 {
			// IN 空集合恒假，避免生成非法 SQL
			return "1 = 0", nil, idx
		}
		var marks []string
		var args []any
		for _, v := range e.Values {
			marks = append(marks, ph())
			args = append(args, v)
		}
		fields := q.renderInFields(e.Field)
		return fields + " " + e.Op + " (" + strings.Join(marks, ", ") + ")", args, idx

	case KindBetween:
		p1 := ph()
		a1 := e.Values[0]
		p2 := ph()
		a2 := e.Values[1]
		return g.QuoteIdent(e.Field) + " " + e.Op + " " + p1 + " AND " + p2, []any{a1, a2}, idx

	default:
		p := ph()
		return g.QuoteIdent(e.Field) + " " + e.Op + " " + p, []any{e.Value}, idx
	}
}

func (q *Query) renderInFields(field string) string {
	g := q.grammar()
	parts := strings.Split(field, ",")
	if len(parts) == 1 {
		return g.QuoteIdent(strings.TrimSpace(field))
	}
	for i, p := range parts {
		parts[i] = g.QuoteIdent(strings.TrimSpace(p))
	}
	return "(" + strings.Join(parts, ", ") + ")"
}
