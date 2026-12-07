package db

import (
	"fmt"
	"slices"
	"strings"
)

// OnConflict 是「插入冲突时怎么办」的描述（对应 PostgreSQL 的
// INSERT ... ON CONFLICT，MySQL 的 INSERT ... ON DUPLICATE KEY UPDATE）。
//
//	db.Table(conn, "counter").
//	    OnConflict("date,channel").           // 冲突键
//	    DoUpdate(map[string]any{"hits": Expr("counter.hits + 1")}).
//	    Insert(map[string]any{"date": d, "channel": ch, "hits": 1})
//
// 为什么需要它：统计类写入的经典问题是「先查再插/更新」在并发下
// 会丢数据——两个请求同时判定「不存在」，然后一个插入失败或互相覆盖。
// ON CONFLICT 把判断与写入合成一条原子语句，数据库保证正确性。
type conflict struct {
	// columns 是冲突判定用的列（唯一索引的列）。
	columns []string
	// update 是要更新的列；空表示「什么都不做」（DO NOTHING）。
	update map[string]any
	// where 是 DO UPDATE 的附加条件。
	where []conflictWhere
}

// conflictWhere 是 DO UPDATE WHERE 的一个条件。
type conflictWhere struct {
	field string
	op    string
	value any
}

// OnConflict 声明冲突判定列（需要这些列上有唯一索引/主键）。
//
// 多个列用逗号分隔或用 variadic 传入，与唯一索引的定义保持一致。
// 列名会拼进 SQL，因此做标识符校验；重复声明的列自动去重——
// Replace 等内部路径会在已有声明之上再追加，不去重会生成
// ON CONFLICT (a, b, a, b) 这类错误目标。
func (q *Query) OnConflict(columns ...string) *Query {
	n := q.clone()
	if len(columns) == 1 && strings.Contains(columns[0], ",") {
		parts := strings.Split(columns[0], ",")
		columns = columns[:0]
		for _, p := range parts {
			if p = strings.TrimSpace(p); p != "" {
				columns = append(columns, p)
			}
		}
	}

	for _, c := range columns {
		if !ValidIdent(c) {
			n.buildErr = fmt.Errorf("db: invalid column name %q in OnConflict", c)
			return n
		}
	}

	if n.conflict == nil {
		n.conflict = &conflict{}
	}
	for _, c := range columns {
		if !slices.Contains(n.conflict.columns, c) {
			n.conflict.columns = append(n.conflict.columns, c)
		}
	}
	return n
}

// DoNothing 冲突时不做任何事（对应 ON CONFLICT DO NOTHING）。
//
// 返回值含义：Insert 返回 0 表示「没插入」（已存在），
// 大于 0 表示真的插入了。
func (q *Query) DoNothing() *Query {
	n := q.clone()
	if n.conflict == nil {
		n.conflict = &conflict{}
	}
	n.conflict.update = nil
	return n
}

// DoUpdate 冲突时更新指定列（对应 ON CONFLICT DO UPDATE SET）。
//
// 值可以是普通 Go 值（走占位符），也可以是 Expr（原样拼进 SQL）：
//
//	DoUpdate(map[string]any{
//	    "hits":      db.Raw("counter.hits + 1"),  // 累加
//	    "updated_at": time.Now(),                  // 字面值
//	})
//
// 用 Raw 时要自己写完整的「表名.列名」，框架不会替你加引号——
// 这是故意的：ON CONFLICT 里的列引用常常是「excluded.xxx」这种
// 特殊形式，框架无法可靠推断。Raw 里的内容会原样拼进 SQL，
// 只能传常量，绝不能拼接用户输入。
func (q *Query) DoUpdate(data map[string]any) *Query {
	n := q.clone()
	if n.conflict == nil {
		n.conflict = &conflict{}
	}
	cp := make(map[string]any, len(data))
	for k, v := range data {
		cp[k] = v
	}
	n.conflict.update = cp
	return n
}

// DoUpdateWhere 给 DO UPDATE 加条件，只有满足时才更新。
//
//	ON CONFLICT (id) DO UPDATE SET ... WHERE counter.hits < 100
//
// op 走值比较白名单（=、<>、>、>=、<、<=、LIKE 族等，见 where.go 的
// opAlias）：这个位置的条件要原样拼进 SQL，与 WhereColumn 同一立场——
// 拼接位置必须有白名单兜底，写错操作符在执行时报错而不是带病运行。
// IN/BETWEEN/NULL 这类无值或需切片的语义与签名不符，不支持
// （需要时请用 DoUpdate 的 Raw 值自行书写）。**行为变更**：原先 op
// 未校验、任意字符串直拼，现在非法操作符记入 buildErr 执行时抛出。
func (q *Query) DoUpdateWhere(field, op string, value any) *Query {
	n := q.clone()
	norm, err := normalizeOp(op)
	if err != nil {
		if n.buildErr == nil {
			n.buildErr = err
		}
		return n
	}
	switch norm {
	case "IN", "NOT IN", "BETWEEN", "NOT BETWEEN", "NULL", "NOTNULL":
		if n.buildErr == nil {
			n.buildErr = fmt.Errorf("db: DoUpdateWhere 不支持操作符 %q（只接受单值比较：=、<>、>、>=、<、<=、LIKE 族）", op)
		}
		return n
	}
	if !ValidIdent(field) {
		if n.buildErr == nil {
			n.buildErr = fmt.Errorf("db: invalid column name %q in DoUpdateWhere", field)
		}
		return n
	}
	if n.conflict == nil {
		n.conflict = &conflict{}
	}
	n.conflict.where = append(n.conflict.where, conflictWhere{field: field, op: norm, value: value})
	return n
}

// buildConflictClause 生成 ON CONFLICT 子句，args 追加到既有参数后。
//
// 不同方言差异很大：
//
//	PostgreSQL  ON CONFLICT (a, b) DO UPDATE SET x = $3 WHERE ...
//	MySQL       ON DUPLICATE KEY UPDATE x = VALUES(x)   ← 没有冲突列的概念
//
// MySQL 的形态没有「冲突列」，因此 columns 只在 PG 下使用。
func (q *Query) buildConflictClause(g Grammar, args *[]any) (string, error) {
	c := q.conflict
	if c == nil {
		return "", nil
	}

	switch g.Name() {
	case "pgsql", "postgres":
		return q.buildPGConflict(g, c, args)
	case "mysql", "mariadb":
		return q.buildMySQLConflict(g, c, args)
	}
	return "", fmt.Errorf("db: OnConflict is not supported by %q dialect", g.Name())
}

// buildPGConflict 生成 PostgreSQL 的 ON CONFLICT。
func (q *Query) buildPGConflict(g Grammar, c *conflict, args *[]any) (string, error) {
	var sb strings.Builder
	sb.WriteString(" ON CONFLICT")

	if len(c.columns) > 0 {
		sb.WriteString(" (")
		for i, col := range c.columns {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(g.QuoteIdent(col))
		}
		sb.WriteString(")")
	}

	if len(c.update) == 0 {
		sb.WriteString(" DO NOTHING")
		return sb.String(), nil
	}

	sb.WriteString(" DO UPDATE SET ")
	for i, k := range sortedKeys(c.update) {
		if !ValidIdent(k) {
			return "", fmt.Errorf("db: invalid column name %q in DoUpdate", k)
		}
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(g.QuoteIdent(k))
		sb.WriteString(" = ")
		sb.WriteString(q.conflictValue(g, c.update[k], args))
	}

	if len(c.where) > 0 {
		sb.WriteString(" WHERE ")
		for i, w := range c.where {
			if i > 0 {
				sb.WriteString(" AND ")
			}
			if !ValidIdent(w.field) {
				return "", fmt.Errorf("db: invalid column name %q in DoUpdateWhere", w.field)
			}
			op := strings.TrimSpace(w.op)
			if op == "" {
				op = "="
			}
			// 必须限定表名：DO UPDATE 的 WHERE 里，裸列名同时能指向
			// 「目标表的旧行」与「待插入的新行」，PG 会报
			// column reference "x" is ambiguous。写上表名就没有歧义。
			sb.WriteString(conflictQualified(g, q.table, w.field))
			sb.WriteString(" ")
			sb.WriteString(op)
			sb.WriteString(" ")
			*args = append(*args, w.value)
			sb.WriteString(g.Placeholder(len(*args)))
		}
	}

	return sb.String(), nil
}

// conflictQualified 给列名加上表限定。
//
// 已经带点（table.col）时保持原样，避免拼成 t.t.col。
func conflictQualified(g Grammar, table, field string) string {
	if strings.Contains(field, ".") {
		return field
	}
	return g.QuoteIdent(table) + "." + g.QuoteIdent(field)
}

// buildMySQLConflict 生成 MySQL 的 ON DUPLICATE KEY UPDATE。
//
// MySQL 没有「指定冲突列」的语法——它按任意唯一键冲突触发。
// 因此 columns 被忽略（调用方写了也不会报错，但确实不起作用），
// 这一点必须写进文档，否则从 PG 迁过来的人会以为它生效了。
func (q *Query) buildMySQLConflict(g Grammar, c *conflict, args *[]any) (string, error) {
	if len(c.update) == 0 {
		// MySQL 没有 DO NOTHING，用「把主键更新成自己」模拟：
		// 这是 MySQL 社区对 INSERT IGNORE 之外最常见的写法，
		// 比 INSERT IGNORE 更安全（后者会吞掉所有错误，包括类型错误）。
		return " ON DUPLICATE KEY UPDATE `id` = `id`", nil
	}

	var sb strings.Builder
	sb.WriteString(" ON DUPLICATE KEY UPDATE ")
	for i, k := range sortedKeys(c.update) {
		if !ValidIdent(k) {
			return "", fmt.Errorf("db: invalid column name %q in DoUpdate", k)
		}
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(g.QuoteIdent(k))
		sb.WriteString(" = ")
		sb.WriteString(q.conflictValue(g, c.update[k], args))
	}
	return sb.String(), nil
}

// conflictValue 生成单个赋值右侧的 SQL。
//
// Expr 原样拼入（由调用方负责正确性），其余走占位符。
func (q *Query) conflictValue(g Grammar, v any, args *[]any) string {
	if r, ok := v.(Raw); ok {
		return string(r)
	}
	*args = append(*args, v)
	return g.Placeholder(len(*args))
}

// HasConflict 报告是否声明了冲突处理（内部用）。
func (q *Query) HasConflict() bool { return q.conflict != nil }

// Raw 是一段原样拼进 SQL 的片段。
//
// 只用于「SQL 表达式」场景（如 ON CONFLICT 里的 `counter.hits + 1`、
// `excluded.updated_at`），这些位置无法用占位符表达。
//
// 安全约束：Raw 的内容必须来自代码里的常量。
// 拼接用户输入等于直接交出 SQL 注入能力——没有任何校验兜底，
// 因为它的用途本来就是「框架不该理解的一段 SQL」。
type Raw string

// ValidIdent 校验标识符（表名、列名）只含字母、数字、下划线与点。
//
// 用于那些「标识符必须拼进 SQL」的位置——占位符只能替代值，
// 替代不了列名，所以列名必须过白名单。
//
// 允许点号是为了支持 table.column 形式；不允许引号与空格，
// 因为本框架的 QuoteIdent 会自己加引号，外部再带引号会变成注入面。
func ValidIdent(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z',
			c >= 'A' && c <= 'Z',
			c >= '0' && c <= '9',
			c == '_', c == '.':
		default:
			return false
		}
	}
	// 不能以点开头/结尾，也不能有连续点
	if s[0] == '.' || s[len(s)-1] == '.' || strings.Contains(s, "..") {
		return false
	}
	return true
}

// ToInsertSQL 返回 INSERT 语句的 SQL 与参数（调试与测试用，不执行）。
//
// 与 ToSQL 的区别：ToSQL 生成 SELECT，这里生成 INSERT。
// 分行是为了让调用方明确「我要看哪种语句」，而不是靠猜。
func (q *Query) ToInsertSQL(data map[string]any, pk ...string) (string, []any) {
	var key string
	if len(pk) > 0 {
		key = pk[0]
	}
	sql, args, _, err := q.buildInsert(data, key)
	if err != nil {
		return "", nil
	}
	return sql, args
}

// ToInsertAllSQL 返回批量 INSERT 的 SQL 与参数（不含冲突子句的独立调试入口）。
func (q *Query) ToInsertAllSQL(rows []map[string]any) (string, []any) {
	if len(rows) == 0 {
		return "", nil
	}

	g := q.grammar()
	cols := sortedKeys(rows[0])

	var sb strings.Builder
	args := make([]any, 0, len(rows)*len(cols))

	sb.WriteString("INSERT INTO ")
	sb.WriteString(g.QuoteIdent(q.table))
	sb.WriteString(" (")
	for i, c := range cols {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(g.QuoteIdent(c))
	}
	sb.WriteString(") VALUES ")

	for r, row := range rows {
		if r > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString("(")
		for i, c := range cols {
			if i > 0 {
				sb.WriteString(", ")
			}
			args = append(args, row[c])
			sb.WriteString(g.Placeholder(len(args)))
		}
		sb.WriteString(")")
	}

	if q.conflict != nil {
		clause, err := q.buildConflictClause(g, &args)
		if err != nil {
			return "", nil
		}
		sb.WriteString(clause)
	}
	return sb.String(), args
}
