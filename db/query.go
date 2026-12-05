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
type Query struct {
	conn Conn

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

// Err 返回链式解析阶段累计的错误。
func (q *Query) Err() error { return q.buildErr }

// New 创建一个绑定到连接的查询构造器。
func New(conn Conn) *Query { return &Query{conn: conn} }

// Table 创建一个指定表的查询构造器。
func Table(conn Conn, name string) *Query { return &Query{conn: conn, table: name} }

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
// 支持 today / yesterday / week / month / year，以数据库时区的 now() 为基准。
// 生成的是半开区间（>= 起点 AND < 终点），可以用上索引。
func (q *Query) WhereTime(field, rule string) *Query {
	f := quoteIdent(field)
	switch strings.ToLower(rule) {
	case "today":
		return q.WhereRaw(f + " >= date_trunc('day', now())").
			WhereRaw(f + " < date_trunc('day', now()) + interval '1 day'")
	case "yesterday":
		return q.WhereRaw(f + " >= date_trunc('day', now()) - interval '1 day'").
			WhereRaw(f + " < date_trunc('day', now())")
	case "week":
		return q.WhereRaw(f + " >= date_trunc('week', now())").
			WhereRaw(f + " < date_trunc('week', now()) + interval '1 week'")
	case "month":
		return q.WhereRaw(f + " >= date_trunc('month', now())").
			WhereRaw(f + " < date_trunc('month', now()) + interval '1 month'")
	case "year":
		return q.WhereRaw(f + " >= date_trunc('year', now())").
			WhereRaw(f + " < date_trunc('year', now()) + interval '1 year'")
	}
	// 未知规则不生成任何条件，避免拼出非法 SQL
	return q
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

// Limit 设置条数；Limit(offset, limit) 同时设置偏移。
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

	var sb strings.Builder
	sb.WriteString("SELECT ")
	if len(q.fields) == 0 {
		sb.WriteString("*")
	} else {
		for i, f := range q.fields {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(renderField(f))
		}
	}
	sb.WriteString(" FROM ")
	sb.WriteString(quoteIdent(q.table))

	var args []any
	if len(q.wheres) > 0 {
		sb.WriteString(" WHERE ")
		s, a := renderWheres(q.wheres, len(args))
		sb.WriteString(s)
		args = append(args, a...)
	}
	if len(q.groups) > 0 {
		sb.WriteString(" GROUP BY ")
		for i, g := range q.groups {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(quoteIdent(g))
		}
	}
	if len(q.orders) > 0 {
		sb.WriteString(" ORDER BY ")
		sb.WriteString(strings.Join(q.orders, ", "))
	}
	if q.limit > 0 {
		sb.WriteString(fmt.Sprintf(" LIMIT %d", q.limit))
	}
	if q.offset > 0 {
		sb.WriteString(fmt.Sprintf(" OFFSET %d", q.offset))
	}
	return sb.String(), args, nil
}

func (q *Query) buildWhereOnly() (string, []any, error) {
	var sb strings.Builder
	if len(q.wheres) > 0 {
		s, a := renderWheres(q.wheres, 0)
		sb.WriteString(s)
		return sb.String(), a, nil
	}
	return "", nil, nil
}

// renderWheres 渲染条件链，start 用于续接占位符序号。
func renderWheres(exprs []Expr, start int) (string, []any) {
	var sb strings.Builder
	var args []any
	idx := start

	for i, e := range exprs {
		if i > 0 {
			sb.WriteString(" ")
			sb.WriteString(e.Logic)
			sb.WriteString(" ")
		}
		s, a, n := renderOne(e, idx)
		sb.WriteString(s)
		args = append(args, a...)
		idx = n
	}
	return sb.String(), args
}

func renderOne(e Expr, idx int) (string, []any, int) {
	ph := func() string {
		idx++
		return fmt.Sprintf("$%d", idx)
	}

	switch e.Kind {
	case KindGroup:
		s, a := renderWheres(e.Group, idx)
		return "(" + s + ")", a, idx + len(a)

	case KindRaw:
		var a []any
		for i := range e.Args {
			a = append(a, e.Args[i])
		}
		// 占位符由调用方用 $n 书写；这里只做参数透传
		return e.Raw, a, idx + len(a)

	case KindColumn:
		return quoteIdent(e.Field) + " " + e.Op + " " + quoteIdent(e.Raw), nil, idx

	case KindNull:
		return quoteIdent(e.Field) + " IS NULL", nil, idx

	case KindNotNull:
		return quoteIdent(e.Field) + " IS NOT NULL", nil, idx

	case KindIn:
		if len(e.Values) == 0 {
			// IN 空集合恒假，避免生成非法 SQL
			return "1 = 0", nil, idx
		}
		var marks []string
		var a []any
		for _, v := range e.Values {
			marks = append(marks, ph())
			a = append(a, v)
		}
		fields := renderInFields(e.Field)
		return fields + " " + e.Op + " (" + strings.Join(marks, ", ") + ")", a, idx

	case KindBetween:
		p1 := ph()
		a1 := e.Values[0]
		p2 := ph()
		a2 := e.Values[1]
		return quoteIdent(e.Field) + " " + e.Op + " " + p1 + " AND " + p2, []any{a1, a2}, idx

	default:
		p := ph()
		return quoteIdent(e.Field) + " " + e.Op + " " + p, []any{e.Value}, idx
	}
}

func renderInFields(field string) string {
	parts := strings.Split(field, ",")
	if len(parts) == 1 {
		return quoteIdent(strings.TrimSpace(field))
	}
	for i, p := range parts {
		parts[i] = quoteIdent(strings.TrimSpace(p))
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

// renderField 处理字段表达式：普通字段加引号，含函数或别名的原样保留。
func renderField(f string) string {
	if strings.ContainsAny(f, "() ") {
		return f
	}
	return quoteIdent(f)
}

// quoteIdent 给标识符加双引号（PostgreSQL 风格），支持 a.b 与别名。
func quoteIdent(id string) string {
	id = strings.TrimSpace(id)
	if id == "" || id == "*" {
		return id
	}
	if strings.Contains(id, "->") || strings.Contains(id, "(") {
		return id
	}
	if i := strings.Index(id, " as "); i > 0 {
		return quoteIdent(id[:i]) + " AS " + quoteIdent(id[i+4:])
	}
	if strings.Contains(id, ".") {
		parts := strings.SplitN(id, ".", 2)
		return quoteIdent(parts[0]) + "." + quoteIdent(parts[1])
	}
	return `"` + strings.ReplaceAll(id, `"`, `""`) + `"`
}
