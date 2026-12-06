package db

import (
	"context"
	"fmt"
	"strings"
)

// JoinType 是连接类型。
type JoinType string

// 支持的连接类型，对应 ThinkPHP 的 join 变体。
const (
	// InnerJoin 只保留两表都匹配的行。
	InnerJoin JoinType = "INNER"
	// LeftJoin 保留左表全部行，右表缺失处为 NULL。
	LeftJoin JoinType = "LEFT"
	// RightJoin 保留右表全部行，左表缺失处为 NULL。
	RightJoin JoinType = "RIGHT"
	// FullJoin 保留两表全部行（PostgreSQL 支持，MySQL 不支持）。
	FullJoin JoinType = "FULL"
	// CrossJoin 笛卡尔积，无条件。
	CrossJoin JoinType = "CROSS"
)

// join 是一个 JOIN 子句。
type join struct {
	Type  JoinType
	Table string // 表名，可含别名（"role r"）
	On    string // ON 条件（原始 SQL，字段引用需自行带引号或用 QuoteIdent）
}

// Query 是查询构造器（对应 ThinkPHP 的 Db::name()）。
//
// 链式方法采用写时复制：每次调用返回新的 *Query，不会污染调用方。
// 这是与 ThinkPHP 的一处刻意偏离（TP 是原地修改），见 docs/m0-review.md。
//
// 语法树覆盖 ThinkPHP 的完整 options：字段、别名、连接、条件、分组、having、
// 排序、分页、联合、锁。SQL 的方言差异全部交给 Grammar，本文件只负责「结构」。
type Query struct {
	conn Conn
	g    Grammar

	ctx       context.Context
	table     string
	alias     string
	fields    []string
	joins     []join
	wheres    []Expr
	groups    []string
	havings   []Expr
	orders    []string
	unions    []union
	limit     int
	offset    int
	distinct  bool
	forUpdate bool

	// conflict 是 INSERT 的冲突处理策略（OnConflict 系列）。
	conflict *conflict

	// buildErr 记录链式解析阶段的错误，延迟到执行时抛出，
	// 这样 Where(...) 仍然可以链式书写而不必每步判错。
	buildErr error
}

// union 是一个 UNION 子句。
type union struct {
	Query *Query
	All   bool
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
	n.joins = append([]join(nil), q.joins...)
	n.wheres = append([]Expr(nil), q.wheres...)
	n.groups = append([]string(nil), q.groups...)
	n.havings = append([]Expr(nil), q.havings...)
	n.orders = append([]string(nil), q.orders...)
	n.unions = append([]union(nil), q.unions...)
	return &n
}

// WithContext 绑定查询使用的 ctx（不设置则用 context.Background）。
func (q *Query) WithContext(ctx context.Context) *Query {
	n := q.clone()
	n.ctx = ctx
	return n
}

// Context 返回查询绑定的 ctx；未设置时返回 nil。
// 供 orm 把查询 ctx 传播到模型实例（Save/Delete 沿用加载时的 ctx）。
func (q *Query) Context() context.Context { return q.ctx }

// Table 设置表名。
func (q *Query) Table(name string) *Query {
	n := q.clone()
	n.table = name
	return n
}

// Alias 设置表别名（对应 ThinkPHP 的 alias()）。
//
//	q.Table(conn, "user").Alias("u").Where("u.id", 1)
func (q *Query) Alias(alias string) *Query {
	n := q.clone()
	n.alias = alias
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

// Distinct 开启去重。
func (q *Query) Distinct(on ...bool) *Query {
	n := q.clone()
	n.distinct = len(on) == 0 || on[0]
	return n
}

// ── JOIN ──────────────────────────────────────────────────────────────

// Join 添加 INNER JOIN。table 可含别名，如 "role r"。
func (q *Query) Join(table, on string) *Query {
	return q.addJoin(InnerJoin, table, on)
}

// LeftJoin 添加 LEFT JOIN。
func (q *Query) LeftJoin(table, on string) *Query {
	return q.addJoin(LeftJoin, table, on)
}

// RightJoin 添加 RIGHT JOIN。
func (q *Query) RightJoin(table, on string) *Query {
	return q.addJoin(RightJoin, table, on)
}

// FullJoin 添加 FULL JOIN（PostgreSQL 支持）。
func (q *Query) FullJoin(table, on string) *Query {
	return q.addJoin(FullJoin, table, on)
}

func (q *Query) addJoin(t JoinType, table, on string) *Query {
	n := q.clone()
	n.joins = append(n.joins, join{Type: t, Table: table, On: on})
	return n
}

// ── 条件 ──────────────────────────────────────────────────────────────

// Where 添加 AND 条件，支持 ThinkPHP 的多形态变参。
func (q *Query) Where(field any, args ...any) *Query {
	return q.addWhere("AND", field, args...)
}

// WhereOr 添加 OR 条件。
func (q *Query) WhereOr(field any, args ...any) *Query {
	return q.addWhere("OR", field, args...)
}

// WhereXor 添加 XOR 条件（对应 TP 的 whereXor）。
func (q *Query) WhereXor(field any, args ...any) *Query {
	return q.addWhere("XOR", field, args...)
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

// WhereNotIn 添加 NOT IN 条件。
func (q *Query) WhereNotIn(field string, values any) *Query {
	return q.addWhere("AND", field, "not in", values)
}

// WhereLike 添加 LIKE 条件。
func (q *Query) WhereLike(field, pattern string) *Query {
	return q.addWhere("AND", field, "like", pattern)
}

// WhereNotLike 添加 NOT LIKE 条件。
func (q *Query) WhereNotLike(field, pattern string) *Query {
	return q.addWhere("AND", field, "not like", pattern)
}

// WhereILike 添加大小写不敏感的 ILIKE（PostgreSQL）。
func (q *Query) WhereILike(field, pattern string) *Query {
	return q.addWhere("AND", field, "ilike", pattern)
}

// WhereBetween 添加 BETWEEN 条件。
func (q *Query) WhereBetween(field string, from, to any) *Query {
	return q.addWhere("AND", field, "between", []any{from, to})
}

// WhereNotBetween 添加 NOT BETWEEN 条件。
func (q *Query) WhereNotBetween(field string, from, to any) *Query {
	return q.addWhere("AND", field, "not between", []any{from, to})
}

// WhereColumn 添加字段间比较条件。
func (q *Query) WhereColumn(a, op, b string) *Query {
	n := q.clone()
	n.wheres = append(n.wheres, Expr{Logic: "AND", Kind: KindColumn, Field: a, Op: op, Raw: b})
	return n
}

// WhereExists 添加 EXISTS 子查询条件。
//
// 回调拿到的是一个独立构造器，直接在其上链式设置（写时复制返回的新值需赋值回去）：
//
//	q.WhereExists(func(sub *db.Query) {
//	    sub = sub.Table(conn, "order").Field("1").WhereColumn("order.uid", "user.id")
//	})
//
// 由于写时复制，更推荐用 WhereRaw 或直接构造子查询：
//
//	sub := db.Table(conn, "order").Field("1").WhereColumn("order.uid", "user.id")
//	q.whereExistsQuery(sub)
func (q *Query) WhereExists(fn func(*Query) *Query) *Query {
	sub := fn(New(q.conn))
	if sub == nil {
		return q
	}
	return q.addWhere("AND", sub)
}

// WhereNotExists 添加 NOT EXISTS 子查询条件。
func (q *Query) WhereNotExists(fn func(*Query) *Query) *Query {
	sub := fn(New(q.conn))
	if sub == nil {
		return q
	}
	e, err := parseWhere("AND", sub)
	n := q.clone()
	if err != nil {
		n.buildErr = err
		return n
	}
	e.Not = true
	n.wheres = append(n.wheres, e)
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

// When 条件成立时才应用回调（对应 ThinkPHP 的 when）。
func (q *Query) When(cond bool, fn func(*Query) *Query) *Query {
	if !cond {
		return q
	}
	return fn(q)
}

// ── 分组 / 排序 / 分页 ────────────────────────────────────────────────

// Group 添加 GROUP BY。
func (q *Query) Group(fields ...string) *Query {
	n := q.clone()
	for _, f := range fields {
		for _, part := range strings.Split(f, ",") {
			if part = strings.TrimSpace(part); part != "" {
				n.groups = append(n.groups, part)
			}
		}
	}
	return n
}

// Having 添加 HAVING 条件（逻辑与 Where 相同，但作用于聚合结果）。
func (q *Query) Having(field any, args ...any) *Query {
	e, err := parseWhere("AND", field, args...)
	n := q.clone()
	if err != nil {
		n.buildErr = err
		return n
	}
	n.havings = append(n.havings, e)
	return n
}

// HavingRaw 添加原生 HAVING 条件。
func (q *Query) HavingRaw(sql string, args ...any) *Query {
	n := q.clone()
	n.havings = append(n.havings, Expr{Logic: "AND", Kind: KindRaw, Raw: sql, Args: args})
	return n
}

// Order 添加排序，如 "id desc"。
func (q *Query) Order(order string) *Query {
	n := q.clone()
	n.orders = append(n.orders, order)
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

// Page 按页码分页（对应 ThinkPHP 的 page($page, $listRows)）。
func (q *Query) Page(page, listRows int) *Query {
	if page < 1 {
		page = 1
	}
	return q.Limit(listRows, (page-1)*listRows)
}

// Lock 添加行锁（SELECT ... FOR UPDATE）。
func (q *Query) Lock(on ...bool) *Query {
	n := q.clone()
	n.forUpdate = len(on) == 0 || on[0]
	return n
}

// Union 合并另一个查询的结果（去重）。
func (q *Query) Union(other *Query) *Query {
	n := q.clone()
	n.unions = append(n.unions, union{Query: other})
	return n
}

// UnionAll 合并另一个查询的结果（不去重）。
func (q *Query) UnionAll(other *Query) *Query {
	n := q.clone()
	n.unions = append(n.unions, union{Query: other, All: true})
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
	if q.distinct {
		sb.WriteString("DISTINCT ")
	}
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
	if q.alias != "" {
		sb.WriteString(" AS ")
		sb.WriteString(g.QuoteIdent(q.alias))
	}

	for _, j := range q.joins {
		sb.WriteString(" ")
		sb.WriteString(string(j.Type))
		sb.WriteString(" JOIN ")
		sb.WriteString(quoteTableRef(g, j.Table))
		if j.On != "" {
			sb.WriteString(" ON ")
			sb.WriteString(j.On)
		}
	}

	var args []any
	idx := 0

	if len(q.wheres) > 0 {
		sb.WriteString(" WHERE ")
		s, a := q.renderWheres(q.wheres, idx)
		sb.WriteString(s)
		args = append(args, a...)
		idx += len(a)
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

	if len(q.havings) > 0 {
		sb.WriteString(" HAVING ")
		s, a := q.renderWheres(q.havings, idx)
		sb.WriteString(s)
		args = append(args, a...)
		idx += len(a)
	}

	if len(q.unions) > 0 {
		base := sb.String()
		var ub strings.Builder
		ub.WriteString("(")
		ub.WriteString(base)
		ub.WriteString(")")
		for _, u := range q.unions {
			if u.Query == nil {
				continue
			}
			usql, uargs, err := u.Query.buildSelect()
			if err != nil {
				return "", nil, err
			}
			if u.All {
				ub.WriteString(" UNION ALL (")
			} else {
				ub.WriteString(" UNION (")
			}
			ub.WriteString(usql)
			ub.WriteString(")")
			args = append(args, uargs...)
		}
		sb.Reset()
		sb.WriteString(ub.String())
	}

	if len(q.orders) > 0 {
		sb.WriteString(" ORDER BY ")
		sb.WriteString(renderOrder(g, q.orders))
	}
	if q.forUpdate {
		sb.WriteString(" FOR UPDATE")
	}
	sb.WriteString(g.Pagination(q.limit, q.offset))

	return sb.String(), args, nil
}

// quoteTableRef 引用表引用：支持 "role r" 这种带别名的写法。
func quoteTableRef(g Grammar, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ref
	}

	i := strings.IndexAny(ref, " \t")
	if i <= 0 {
		return g.QuoteIdent(ref)
	}

	table := strings.TrimSpace(ref[:i])
	alias := strings.TrimSpace(ref[i:])
	// 去掉可选的 AS 关键字（大小写不敏感，但不改动别名本身）
	if len(alias) > 3 && strings.EqualFold(alias[:3], "as ") {
		alias = strings.TrimSpace(alias[3:])
	}
	if alias == "" {
		return g.QuoteIdent(table)
	}
	return g.QuoteIdent(table) + " AS " + g.QuoteIdent(alias)
}

// renderOrder 渲染排序子句：字段名加引号，方向原样保留。
func renderOrder(g Grammar, orders []string) string {
	out := make([]string, 0, len(orders))
	for _, o := range orders {
		o = strings.TrimSpace(o)
		lower := strings.ToLower(o)
		switch lower {
		case "rand()", "random()", "random":
			out = append(out, "RANDOM()")
			continue
		}
		field, dir := o, ""
		for _, suffix := range []string{" desc", " asc"} {
			if strings.HasSuffix(strings.ToLower(o), suffix) {
				field = strings.TrimSpace(o[:len(o)-len(suffix)])
				dir = strings.ToUpper(strings.TrimSpace(suffix))
				break
			}
		}
		quoted := g.QuoteIdent(field)
		if dir != "" {
			quoted += " " + dir
		}
		out = append(out, quoted)
	}
	return strings.Join(out, ", ")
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

	case KindExists:
		sub, ok := e.Value.(*Query)
		if !ok || sub == nil {
			return "1 = 0", nil, idx
		}
		sql, args, err := sub.buildSelect()
		if err != nil {
			return "1 = 0", nil, idx
		}
		keyword := "EXISTS"
		if e.Not {
			keyword = "NOT EXISTS"
		}
		return keyword + " (" + sql + ")", args, idx + len(args)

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
