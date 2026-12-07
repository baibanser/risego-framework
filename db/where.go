package db

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// 条件类型。
const (
	KindBasic   = "basic"   // "field" op $n
	KindIn      = "in"      // "field" IN ($1,$2)
	KindBetween = "between" // "field" BETWEEN $1 AND $2
	KindNull    = "null"    // "field" IS NULL
	KindNotNull = "notnull" // "field" IS NOT NULL
	KindColumn  = "column"  // "a" op "b"
	KindRaw     = "raw"     // 原样 SQL
	KindGroup   = "group"   // ( ... )
	KindExists  = "exists"  // EXISTS ( ... )
)

// Expr 是一个查询条件节点。
type Expr struct {
	Logic  string // AND / OR / XOR
	Kind   string
	Field  string
	Op     string
	Value  any
	Values []any
	Raw    string
	Args   []any
	Group  []Expr
	Not    bool
}

// opAlias 是运算符别名表，同时兼任白名单——不在表内一律拒绝，杜绝拼接注入。
var opAlias = map[string]string{
	"=":           "=",
	"eq":          "=",
	"<>":          "<>",
	"neq":         "<>",
	"!=":          "<>",
	">":           ">",
	"gt":          ">",
	">=":          ">=",
	"egt":         ">=",
	"<":           "<",
	"lt":          "<",
	"<=":          "<=",
	"elt":         "<=",
	"like":        "LIKE",
	"not like":    "NOT LIKE",
	"notlike":     "NOT LIKE",
	"ilike":       "ILIKE",
	"not ilike":   "NOT ILIKE",
	"notilike":    "NOT ILIKE",
	"in":          "IN",
	"not in":      "NOT IN",
	"notin":       "NOT IN",
	"between":     "BETWEEN",
	"not between": "NOT BETWEEN",
	"notbetween":  "NOT BETWEEN",
	"null":        "NULL",
	"notnull":     "NOTNULL",
}

func normalizeOp(op string) (string, error) {
	v, ok := opAlias[strings.ToLower(strings.TrimSpace(op))]
	if !ok {
		return "", fmt.Errorf("db: unsupported operator %q", op)
	}
	return v, nil
}

// columnOpAlias 是字段对字段比较（WhereColumn）的白名单。与 opAlias 分开维护：
// 值比较专用的 IN/BETWEEN/NULL 等在两列之间语义不成立，不得混入。
//
// 除基础比较符外，定点收录以下几类——它们都是完整 token 的精确匹配，
// 进白名单不存在拼接面；无法枚举的操作符（自定义 extensions、~~ 等）
// 请显式走 WhereColumnRaw：
//
//   - LIKE 族（含别名）：另一列作为模式，如 code LIKE pattern_col
//   - PG 正则：~ / !~ / ~* / !~*
//   - PG 全文检索与相似度：@@（tsvector @@ tsquery）、%（pg_trgm）
//   - PG 区间重叠：OVERLAPS（valid_from OVERLAPS valid_until）
//   - SIMILAR TO / NOT SIMILAR TO：SQL 标准正则
//   - <=>：MySQL null 安全等号（服务 grammar/mysql 的 SQL 生成）
//   - @> / <@ / && / IS [NOT] DISTINCT FROM：数组/jsonb/行比较
var columnOpAlias = map[string]string{
	"=":                    "=",
	"eq":                   "=",
	"<>":                   "<>",
	"neq":                  "<>",
	"!=":                   "<>",
	">":                    ">",
	"gt":                   ">",
	">=":                   ">=",
	"egt":                  ">=",
	"<":                    "<",
	"lt":                   "<",
	"<=":                   "<=",
	"elt":                  "<=",
	"like":                 "LIKE",
	"not like":             "NOT LIKE",
	"notlike":              "NOT LIKE",
	"ilike":                "ILIKE",
	"not ilike":            "NOT ILIKE",
	"notilike":             "NOT ILIKE",
	"similar to":           "SIMILAR TO",
	"not similar to":       "NOT SIMILAR TO",
	"~":                    "~",
	"!~":                   "!~",
	"~*":                   "~*",
	"!~*":                  "!~*",
	"@@":                   "@@",
	"%":                    "%",
	"overlaps":             "OVERLAPS",
	"@>":                   "@>",
	"<@":                   "<@",
	"&&":                   "&&",
	"<=>":                  "<=>",
	"is distinct from":     "IS DISTINCT FROM",
	"is not distinct from": "IS NOT DISTINCT FROM",
}

func normalizeColumnOp(op string) (string, error) {
	v, ok := columnOpAlias[strings.ToLower(strings.TrimSpace(op))]
	if !ok {
		return "", fmt.Errorf("db: unsupported column operator %q（只接受白名单内的操作符：基础比较、LIKE 族、PG 定点收录，见 WhereColumn 文档；其余请用 WhereColumnRaw）", op)
	}
	return v, nil
}

// parseWhere 把 ThinkPHP 风格的变参解析成一个条件节点。
//
//	Where("id", 1)
//	Where("age", ">", 18)
//	Where("id", "in", []int{1, 2})
//	Where(map[string]any{"a": 1, "b": 2})
//	Where(func(q *Query) { q.WhereRaw("x > 0") })
func parseWhere(logic string, field any, args ...any) (Expr, error) {
	logic = strings.ToUpper(logic)
	if logic != "OR" && logic != "XOR" {
		logic = "AND"
	}

	switch f := field.(type) {
	case string:
		return parseFieldExpr(logic, f, args)

	case map[string]any:
		keys := make([]string, 0, len(f))
		for k := range f {
			keys = append(keys, k)
		}
		sort.Strings(keys) // 保证 SQL 稳定，便于契约测试
		group := Expr{Logic: logic, Kind: KindGroup}
		for _, k := range keys {
			group.Group = append(group.Group, Expr{
				Logic: "AND", Kind: KindBasic, Field: k, Op: "=", Value: f[k],
			})
		}
		return group, nil

	case []string:
		if len(args) < 2 {
			return Expr{}, fmt.Errorf("db: where([]string, ...) requires operator and value")
		}
		op, err := normalizeOp(fmt.Sprint(args[0]))
		if err != nil {
			return Expr{}, err
		}
		if op != "IN" && op != "NOT IN" {
			return Expr{}, fmt.Errorf("db: where([]string, ...) only supports in / not in, got %q", op)
		}
		return Expr{Logic: logic, Kind: KindIn, Field: strings.Join(f, ","), Op: op, Values: toSlice(args[1])}, nil

	case func(*Cond):
		c := &Cond{}
		f(c)
		if c.err != nil {
			// 闭包内解析失败必须透传，否则条件被静默丢弃
			//（丢一条租户/权限过滤等于丢掉整个隔离边界）。
			return Expr{}, c.err
		}
		return Expr{Logic: logic, Kind: KindGroup, Group: c.exprs}, nil

	case func(*Query):
		c := New(nil)
		f(c)
		return Expr{Logic: logic, Kind: KindExists, Value: c}, nil

	case *Query:
		return Expr{Logic: logic, Kind: KindExists, Value: f}, nil

	case Expr:
		f.Logic = logic
		return f, nil
	}

	return Expr{}, fmt.Errorf("db: unsupported where argument type %T", field)
}

func parseFieldExpr(logic, field string, args []any) (Expr, error) {
	switch len(args) {
	case 0:
		// Where("deleted_at") 无意义，直接报错，避免静默生成错误 SQL
		return Expr{}, fmt.Errorf("db: where(%q) requires a value", field)

	case 1:
		v := args[0]
		// Where("id", subQuery) → EXISTS 子查询
		if sub, ok := v.(*Query); ok {
			return Expr{Logic: logic, Kind: KindExists, Value: sub}, nil
		}
		// 兼容 ThinkPHP 的 where('deleted_at', 'null') 写法
		if s, ok := v.(string); ok {
			switch strings.ToLower(strings.TrimSpace(s)) {
			case "null":
				return Expr{Logic: logic, Kind: KindNull, Field: field}, nil
			case "notnull", "not null":
				return Expr{Logic: logic, Kind: KindNotNull, Field: field}, nil
			}
		}
		if isSlice(v) {
			return Expr{Logic: logic, Kind: KindIn, Field: field, Op: "IN", Values: toSlice(v)}, nil
		}
		return Expr{Logic: logic, Kind: KindBasic, Field: field, Op: "=", Value: v}, nil

	default:
		opText, ok := args[0].(string)
		if !ok {
			return Expr{}, fmt.Errorf("db: where(%q, ...) operator must be string, got %T", field, args[0])
		}
		op, err := normalizeOp(opText)
		if err != nil {
			return Expr{}, err
		}
		v := args[1]

		switch op {
		case "NULL":
			return Expr{Logic: logic, Kind: KindNull, Field: field}, nil
		case "NOTNULL":
			return Expr{Logic: logic, Kind: KindNotNull, Field: field}, nil
		case "IN", "NOT IN":
			if !isSlice(v) {
				return Expr{}, fmt.Errorf("db: where(%q, %q, ...) expects a slice, got %T", field, opText, v)
			}
			return Expr{Logic: logic, Kind: KindIn, Field: field, Op: op, Values: toSlice(v)}, nil
		case "BETWEEN", "NOT BETWEEN":
			vals := toSlice(v)
			if len(vals) != 2 {
				return Expr{}, fmt.Errorf("db: where(%q, %q, ...) expects 2 values, got %d", field, opText, len(vals))
			}
			return Expr{Logic: logic, Kind: KindBetween, Field: field, Op: op, Values: vals}, nil
		default:
			return Expr{Logic: logic, Kind: KindBasic, Field: field, Op: op, Value: v}, nil
		}
	}
}

func isSlice(v any) bool {
	if v == nil {
		return false
	}
	rv := reflect.ValueOf(v)
	return rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array
}

func toSlice(v any) []any {
	if v == nil {
		return nil
	}
	if s, ok := v.([]any); ok {
		return s
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return []any{v}
	}
	out := make([]any, rv.Len())
	for i := range rv.Len() {
		out[i] = rv.Index(i).Interface()
	}
	return out
}

// Cond 是条件分组内的原地构造器。
//
// 与 Query 的写时复制不同，Cond 的方法原地追加——它的生命周期被限制在闭包内，
// 不存在共享与污染问题；只有这样才能还原 ThinkPHP 的写法：
//
//	q.WhereGroup(func(g *db.Cond) {
//	    g.Where("a", 1).WhereOr("b", 2)
//	})
type Cond struct {
	exprs []Expr

	// err 记录分组内第一条解析错误。分组闭包没有返回值，
	// 错误由 WhereGroup 收尾时合并进 Query.buildErr，执行时统一抛出——
	// 条件绝不静默丢失（拼错操作符 = 租户隔离失效那一类事故）。
	err error
}

// Where 追加 AND 条件。
func (c *Cond) Where(field any, args ...any) *Cond {
	c.add("AND", field, args...)
	return c
}

// WhereOr 追加 OR 条件。
func (c *Cond) WhereOr(field any, args ...any) *Cond {
	c.add("OR", field, args...)
	return c
}

// WhereXor 追加 XOR 条件（对应 TP 的 whereXor）。
//
// PostgreSQL 的 XOR 在表达式层面可用 ^ 或 <>，但这里是语句级的
// 条件连接词（a XOR b），与 AND/OR 同位，直接透传给渲染层。
func (c *Cond) WhereXor(field any, args ...any) *Cond {
	c.add("XOR", field, args...)
	return c
}

// WhereRaw 追加原生条件。
func (c *Cond) WhereRaw(sql string, args ...any) *Cond {
	c.exprs = append(c.exprs, Expr{Logic: "AND", Kind: KindRaw, Raw: sql, Args: args})
	return c
}

// WhereNull 追加 IS NULL。
func (c *Cond) WhereNull(field string) *Cond {
	c.exprs = append(c.exprs, Expr{Logic: "AND", Kind: KindNull, Field: field})
	return c
}

// WhereIn 追加 IN。
func (c *Cond) WhereIn(field string, values any) *Cond {
	c.exprs = append(c.exprs, Expr{Logic: "AND", Kind: KindIn, Field: field, Op: "IN", Values: toSlice(values)})
	return c
}

// WhereBetween 追加 BETWEEN。
func (c *Cond) WhereBetween(field string, from, to any) *Cond {
	c.exprs = append(c.exprs, Expr{Logic: "AND", Kind: KindBetween, Field: field, Op: "BETWEEN", Values: []any{from, to}})
	return c
}

// WhereColumn 追加字段比较。op 走白名单（见 columnOpAlias），
// 校验失败记入分组错误、执行时抛出——不静默丢条件。
func (c *Cond) WhereColumn(a, op, b string) *Cond {
	norm, err := normalizeColumnOp(op)
	if err != nil {
		if c.err == nil {
			c.err = err
		}
		return c
	}
	c.exprs = append(c.exprs, Expr{Logic: "AND", Kind: KindColumn, Field: a, Op: norm, Raw: b})
	return c
}

// WhereColumnRaw 追加字段比较，op 不做白名单校验，原样拼进 SQL。
//
// 逃生口：服务自定义操作符（extensions、~~ 等）这类无法枚举的场景。
// op 属于可信输入（见包文档「标识符与值」），严禁来自用户数据；
// 能用 WhereColumn 白名单覆盖的场景一律优先用 WhereColumn。
func (c *Cond) WhereColumnRaw(a, op, b string) *Cond {
	c.exprs = append(c.exprs, Expr{Logic: "AND", Kind: KindColumn, Field: a, Op: op, Raw: b})
	return c
}

func (c *Cond) add(logic string, field any, args ...any) {
	e, err := parseWhere(logic, field, args...)
	if err != nil {
		if c.err == nil {
			c.err = err
		}
		return
	}
	c.exprs = append(c.exprs, e)
}
