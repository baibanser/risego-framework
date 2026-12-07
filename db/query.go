package db

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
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

	// softField 记录软删除条件字段（SoftDeleteScope 设置）。
	// WithTrashed/OnlyTrashed 靠它精确定位并移除/反转该条件，
	// 而不是重建查询——重建会把链上已有的业务条件一并丢掉。
	softField string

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

// Table 设置表名。走标识符通道，视为可信输入（见包文档「标识符与值」）。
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
// 走标识符通道，允许多种 SQL 表达式，因此视为可信输入（见包文档）。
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
//
// table 与 on 都是 SQL 片段（on 原样拼入条件），视为可信输入。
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
	if c.err != nil {
		// 分组内解析失败：条件全部作废并记入 buildErr，执行时抛出。
		// 静默丢弃会变成「租户隔离悄悄失效」级别的事故。
		if n.buildErr == nil {
			n.buildErr = c.err
		}
		return n
	}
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

// SoftDeleteScope 标记软删除作用域：追加 field IS NULL 并记住字段。
//
// OnlyTrashed / WithoutSoftDelete 靠这个标记精确定位软删除条件——
// 用「按字段移除」而不是「重建查询」，链上已有的条件（全局作用域、
// 租户过滤）不会丢失。
func (q *Query) SoftDeleteScope(field string) *Query {
	n := q.clone()
	n.wheres = append(n.wheres, Expr{Logic: "AND", Kind: KindNull, Field: field})
	n.softField = field
	return n
}

// WithoutSoftDelete 移除软删除条件（保留其余全部条件）。
// 没有标记过软删除时原样返回。
func (q *Query) WithoutSoftDelete() *Query {
	if q.softField == "" {
		return q
	}
	n := q.clone()
	n.wheres = filterExprs(n.wheres, n.softField, false)
	n.softField = ""
	return n
}

// OnlySoftDelete 把软删除条件反转为 field IS NOT NULL（保留其余全部条件）。
// 没有标记过软删除时原样返回。
func (q *Query) OnlySoftDelete() *Query {
	if q.softField == "" {
		return q
	}
	n := q.clone()
	n.wheres = filterExprs(n.wheres, n.softField, true)
	return n
}

// filterExprs 移除（invert=false）或反转为 IS NOT NULL（invert=true）
// 所有 KindNull 且字段匹配的条目。
func filterExprs(exprs []Expr, field string, invert bool) []Expr {
	out := exprs[:0:0]
	for _, e := range exprs {
		if e.Kind == KindNull && e.Field == field {
			if invert {
				out = append(out, Expr{Logic: e.Logic, Kind: KindNotNull, Field: field})
			}
			continue
		}
		out = append(out, e)
	}
	return out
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

// WhereColumn 添加字段间比较条件。op 走白名单（见 where.go 的 columnOpAlias），
// 校验失败记入 buildErr 执行时抛出——与「绝不静默丢条件」的立场一致。
// 无法枚举的操作符（extensions、~~ 等）请用 WhereColumnRaw。
func (q *Query) WhereColumn(a, op, b string) *Query {
	norm, err := normalizeColumnOp(op)
	if err != nil {
		n := q.clone()
		if n.buildErr == nil {
			n.buildErr = err
		}
		return n
	}
	n := q.clone()
	n.wheres = append(n.wheres, Expr{Logic: "AND", Kind: KindColumn, Field: a, Op: norm, Raw: b})
	return n
}

// WhereColumnRaw 添加字段间比较条件，op 不做白名单校验，原样拼进 SQL。
//
// 逃生口：服务自定义操作符（extensions、~~ 等）这类无法枚举的场景。
// op 属于可信输入（见包文档「标识符与值」），严禁来自用户数据；
// 能用 WhereColumn 白名单覆盖的场景一律优先用 WhereColumn。
func (q *Query) WhereColumnRaw(a, op, b string) *Query {
	n := q.clone()
	n.wheres = append(n.wheres, Expr{Logic: "AND", Kind: KindColumn, Field: a, Op: op, Raw: b})
	return n
}

// WhereExists 添加 EXISTS 子查询条件。
//
// 回调拿到的是一个独立构造器，在返回值上链式设置（写时复制）：
//
//	q.WhereExists(func(sub *db.Query) *db.Query {
//	    return sub.Table(conn, "order").Field("1").WhereColumn("order.uid", "=", "user.id")
//	})
//
// 回调返回 nil 视为构造错误：条件记入 buildErr 执行时抛出，
// 而不是静默丢弃（丢一条 EXISTS 可能等于丢掉整个权限边界）。
func (q *Query) WhereExists(fn func(*Query) *Query) *Query {
	sub := fn(New(q.conn))
	if sub == nil {
		n := q.clone()
		if n.buildErr == nil {
			n.buildErr = fmt.Errorf("db: WhereExists 回调返回 nil，子查询条件丢失")
		}
		return n
	}
	return q.addWhere("AND", sub)
}

// WhereNotExists 添加 NOT EXISTS 子查询条件。
//
// 回调返回 nil 同 WhereExists：记入 buildErr 执行时抛出，不静默丢弃。
func (q *Query) WhereNotExists(fn func(*Query) *Query) *Query {
	sub := fn(New(q.conn))
	if sub == nil {
		n := q.clone()
		if n.buildErr == nil {
			n.buildErr = fmt.Errorf("db: WhereNotExists 回调返回 nil，子查询条件丢失")
		}
		return n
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
// 规则拼错时记入 buildErr 执行时抛出——报表查询静默丢过滤器比报错更糟。
func (q *Query) WhereTime(field, rule string) *Query {
	g := q.grammar()
	cond, args, ok := g.TimeRange(g.QuoteIdent(field), TimeRule(strings.ToLower(rule)))
	if !ok {
		n := q.clone()
		if n.buildErr == nil {
			n.buildErr = fmt.Errorf("db: 未知 whereTime 规则 %q（支持 today/yesterday/week/month/year）", rule)
		}
		return n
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

// Group 添加 GROUP BY。走标识符通道，视为可信输入（见包文档）。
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
//
// 入参是 SQL 片段而非单纯的列名：允许 "count(*) desc" 这类表达式，
// 因此被视为**可信输入**——严禁直接来自用户数据（见包文档
// 「标识符与值」）。把请求参数映射成排序请用 OrderSafe。
func (q *Query) Order(order string) *Query {
	n := q.clone()
	n.orders = append(n.orders, order)
	return n
}

var (
	// orderFieldRe 只接受普通列名，或带一个表前缀的列名。
	orderFieldRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)
	orderDirRe   = regexp.MustCompile(`(?i)^(?:asc|desc)?$`)
)

// OrderSafe 追加排序，但只接受安全标识符与显式方向。
//
// 与 Order 的区别：Order 收 SQL 片段（可含 "(" / "->" 表达式），视为可信输入；
// OrderSafe 面向「请求参数 → 排序」的映射，field 必须匹配 [A-Za-z_][A-Za-z0-9_]*
// （可带一个 . 前缀），dir 只能是 asc / desc / 空。校验失败记入 buildErr，
// 执行时抛出——与 db 层「绝不静默丢条件」的立场一致，不做降级忽略。
//
//	q.OrderSafe(r.URL.Query().Get("sort"), r.URL.Query().Get("dir"))
func (q *Query) OrderSafe(field, dir string) *Query {
	n := q.clone()
	field = strings.TrimSpace(field)
	dir = strings.TrimSpace(dir)

	if !orderFieldRe.MatchString(field) {
		if n.buildErr == nil {
			n.buildErr = fmt.Errorf("db: unsafe order field %q（只接受形如 col 或 tbl.col 的标识符）", field)
		}
		return n
	}
	if !orderDirRe.MatchString(dir) {
		if n.buildErr == nil {
			n.buildErr = fmt.Errorf("db: unsafe order direction %q（只接受 asc / desc）", dir)
		}
		return n
	}

	if dir != "" {
		field += " " + strings.ToLower(dir)
	}
	n.orders = append(n.orders, field)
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
	sql, args, _, err := q.buildSelectAt(0)
	return sql, args, err
}

// buildSelectAt 从 start 续接占位符序号渲染 SELECT。
// start 是「已占用的占位符个数」：本查询生成的第一个占位符是 start+1。
// EXISTS 子查询、UNION 各臂都通过它续接外层计数——这是 B1 修复的核心：
// 此前各子构造器独立从 $1 计数，外层带参数时占位符冲突、参数错绑。
// 返回的 end 是本查询占用的最大序号，供调用方（EXISTS/UNION）继续续接。
func (q *Query) buildSelectAt(start int) (string, []any, int, error) {
	if q.buildErr != nil {
		// 链式解析阶段的错误在渲染时统一抛出。此前这里不查 buildErr，
		// 子查询（EXISTS）内解析失败的条件会被静默跳过——外层
		// 只查自己的 buildErr，根本看不见子查询的错。
		return "", nil, start, q.buildErr
	}
	if q.table == "" {
		return "", nil, start, fmt.Errorf("db: table not set")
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
	idx := start

	if len(q.wheres) > 0 {
		sb.WriteString(" WHERE ")
		s, a, end, err := q.renderWheres(q.wheres, idx)
		if err != nil {
			return "", nil, start, err
		}
		sb.WriteString(s)
		args = append(args, a...)
		idx = end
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
		s, a, end, err := q.renderWheres(q.havings, idx)
		if err != nil {
			return "", nil, start, err
		}
		sb.WriteString(s)
		args = append(args, a...)
		idx = end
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
			// 每臂从当前已用序号续接：占位符在整条合并语句里唯一递增，
			// 不再各自从 $1 起算（B1）。
			usql, uargs, uend, err := u.Query.buildSelectAt(idx)
			if err != nil {
				return "", nil, start, err
			}
			if u.All {
				ub.WriteString(" UNION ALL (")
			} else {
				ub.WriteString(" UNION (")
			}
			ub.WriteString(usql)
			ub.WriteString(")")
			args = append(args, uargs...)
			idx = uend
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

	return sb.String(), args, idx, nil
}

// renumberPlaceholders 把 Raw 文本中的 $N 占位符统一平移 offset 个序号。
// Raw 条件里的 $1..$k 与 k 个参数一一对应，平移后在外层已有参数时也能正确绑定。
func renumberPlaceholders(raw string, offset int) string {
	if offset <= 0 {
		return raw
	}
	var b strings.Builder
	b.Grow(len(raw) + 8)
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '$' && i+1 < len(raw) && raw[i+1] >= '1' && raw[i+1] <= '9' {
			j := i + 1
			n := 0
			for j < len(raw) && raw[j] >= '0' && raw[j] <= '9' {
				n = n*10 + int(raw[j]-'0')
				j++
			}
			b.WriteString("$")
			b.WriteString(strconv.Itoa(n + offset))
			i = j - 1
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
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
		// TP 迁移用户写 Order("id desc, name asc") 是本能行为：
		// 按顶层逗号拆段（括号内的逗号是表达式的一部分，不拆），
		// 逐段走「方向词识别 + 引用」。整串加引号会生成非法 SQL。
		for _, part := range splitTopLevel(o, ',') {
			out = append(out, renderOrderOne(g, part))
		}
	}
	return strings.Join(out, ", ")
}

// splitTopLevel 按逗号拆分顶层段：括号深度为 0 的逗号才拆分。
func splitTopLevel(s string, sep byte) []string {
	var out []string
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
		case sep:
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, s[start:])
	return out
}

// renderOrderOne 渲染单个排序段：方向词识别 + RANDOM() + 引用。
func renderOrderOne(g Grammar, o string) string {
	o = strings.TrimSpace(o)
	lower := strings.ToLower(o)
	switch lower {
	case "rand()", "random()", "random":
		return "RANDOM()"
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
	return quoted
}

// renderWheres 渲染条件链，start 用于续接占位符序号。
// 子查询（EXISTS）等构建失败时返回错误，绝不静默降级。
func (q *Query) renderWheres(exprs []Expr, start int) (string, []any, int, error) {
	idx := start
	var args []any
	// prev 始终是「已渲染条件的完整文本」：XOR 展开需要拿前文整体做布尔重写。
	var prev string

	for i, e := range exprs {
		s, a, end, err := q.renderOne(e, idx)
		if err != nil {
			return "", nil, idx, err
		}
		args = append(args, a...)
		idx = end

		if i == 0 {
			prev = s
			continue
		}
		logic := e.Logic
		if strings.EqualFold(logic, "XOR") {
			// PostgreSQL 没有语句级 XOR 关键字。按左结合展开为布尔等价式：
			//   a XOR b  ≡  (a AND NOT b) OR (NOT a AND b)
			// 对 NULL 的语义与 MySQL 一致（任一侧 NULL 结果为 NULL，
			// WHERE 视为不匹配）。占位符按编号绑定，复用无需重排参数。
			// 展开式整体再包一层括号：顶层是裸露的 OR，
			// 若不括起来，后续 AND 条件会因 AND 优先级高于 OR
			// 只结合到第二个 OR 臂（a XOR b AND c 会变成
			// (a XOR b) OR ((NOT a AND b) AND c)），
			// 后续再接 XOR 时左结合重写也会拿到错误的前文边界。
			prev = "(( ( " + prev + " ) AND NOT ( " + s +
				" )) OR (( NOT ( " + prev + " )) AND ( " + s + " )))"
			continue
		}
		prev = prev + " " + logic + " " + s
	}
	return prev, args, idx, nil
}

func (q *Query) renderOne(e Expr, idx int) (string, []any, int, error) {
	g := q.grammar()
	ph := func() string {
		idx++
		return g.Placeholder(idx)
	}

	switch e.Kind {
	case KindGroup:
		s, a, end, err := q.renderWheres(e.Group, idx)
		if err != nil {
			return "", nil, idx, err
		}
		return "(" + s + ")", a, end, nil

	case KindRaw:
		args := e.Args
		// Raw 文本里的 $N 占位符按「调用方写了 $1..$k 对应 k 个参数」的约定
		// 重编号到当前渲染位置——否则外层已有参数时必然冲突
		// （这条此前是静默错绑的隐患）。没有参数时文本不动。
		if len(args) > 0 {
			args = append([]any(nil), e.Args...)
			e.Raw = renumberPlaceholders(e.Raw, idx)
		}
		return e.Raw, args, idx + len(args), nil

	case KindExists:
		sub, ok := e.Value.(*Query)
		if !ok || sub == nil {
			return "", nil, idx, fmt.Errorf("db: EXISTS 条件缺少子查询")
		}
		sql, args, end, err := sub.buildSelectAt(idx)
		if err != nil {
			// 子查询构建失败必须向上抛错。此前静默降级为 "1 = 0"：
			// 对 EXISTS 是 fail-closed 尚可接受，但对 NOT EXISTS 是
			// 恒真（fail-open），会把「权限边界条件失效」伪装成
			// 「查询通过」，与 B3 杜绝静默丢条件的立场相悖。
			return "", nil, idx, err
		}
		keyword := "EXISTS"
		if e.Not {
			keyword = "NOT EXISTS"
		}
		// 子查询的占位符从 idx+1 续接外层计数，end 是子查询用到的最大序号。
		return keyword + " (" + sql + ")", args, end, nil

	case KindColumn:
		return g.QuoteIdent(e.Field) + " " + e.Op + " " + g.QuoteIdent(e.Raw), nil, idx, nil

	case KindNull:
		return g.QuoteIdent(e.Field) + " IS NULL", nil, idx, nil

	case KindNotNull:
		return g.QuoteIdent(e.Field) + " IS NOT NULL", nil, idx, nil

	case KindIn:
		if len(e.Values) == 0 {
			// IN 空集合恒假，避免生成非法 SQL
			return "1 = 0", nil, idx, nil
		}
		var marks []string
		var args []any
		for _, v := range e.Values {
			marks = append(marks, ph())
			args = append(args, v)
		}
		fields := q.renderInFields(e.Field)
		return fields + " " + e.Op + " (" + strings.Join(marks, ", ") + ")", args, idx, nil

	case KindBetween:
		p1 := ph()
		a1 := e.Values[0]
		p2 := ph()
		a2 := e.Values[1]
		return g.QuoteIdent(e.Field) + " " + e.Op + " " + p1 + " AND " + p2, []any{a1, a2}, idx, nil

	default:
		p := ph()
		return g.QuoteIdent(e.Field) + " " + e.Op + " " + p, []any{e.Value}, idx, nil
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
