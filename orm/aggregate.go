package orm

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/baibanser/risego-framework/db"
)

// 本文件实现 WithSum / WithMax / WithMin / WithAvg（对应 ThinkPHP 的
// withSum / withMax / withMin / withAvg）。
//
// 与 WithCount 共用同一套机制：一次 GROUP BY 查询拿到所有父对象的聚合值，
// 再按父键回填。差别只在 SQL 的聚合函数与结果类型（float64 而非 int64）。
//
//	orm.Of[User](conn).WithSum("orders", "amount").Select()
//	u.RelationSum("orders", "amount")   // 该用户的订单总额
//	u.ToMap()["orders_sum_amount"]      // 输出时自动带上
//
// 为什么结果统一用 float64：SUM/AVG 在 PG 里可能是 numeric，
// 也可能是 bigint；统一成 float64 后调用方不必关心列的原始类型。
// 需要精确金额时请自己用 decimal 类型从关联里算——float64 不适合记账。

// aggregate 是一次聚合的描述：对哪个关联、哪个字段、做哪种运算。
type aggregate struct {
	relation string // 关联名
	column   string // 关联表上的列
	fn       string // SUM / MAX / MIN / AVG（大写，直接拼进 SQL）
}

// aggKey 返回聚合值的存储键。
//
// 命名与 TP 一致：`{关联}_{函数}_{字段}`，如 orders_sum_amount。
// 之所以把字段名也带上，是因为同一个关联可能聚合多个列
// （订单总额与订单最大金额）。
func (a aggregate) key() string {
	return strings.ToLower(a.relation) + "_" + strings.ToLower(a.fn) + "_" + strings.ToLower(a.column)
}

// WithSum 统计关联字段之和（对应 ThinkPHP 的 withSum）。
func (m *Model[T]) WithSum(relation, column string) *Model[T] {
	return m.withAggregate(aggregate{relation: relation, column: column, fn: "SUM"})
}

// WithMax 统计关联字段最大值。
func (m *Model[T]) WithMax(relation, column string) *Model[T] {
	return m.withAggregate(aggregate{relation: relation, column: column, fn: "MAX"})
}

// WithMin 统计关联字段最小值。
func (m *Model[T]) WithMin(relation, column string) *Model[T] {
	return m.withAggregate(aggregate{relation: relation, column: column, fn: "MIN"})
}

// WithAvg 统计关联字段平均值。
func (m *Model[T]) WithAvg(relation, column string) *Model[T] {
	return m.withAggregate(aggregate{relation: relation, column: column, fn: "AVG"})
}

func (m *Model[T]) withAggregate(a aggregate) *Model[T] {
	n := *m
	n.withAggs = append(append([]aggregate{}, m.withAggs...), a)
	return &n
}

// attachAggregates 把聚合结果写回父对象。
func attachAggregates(parents []any, parentKey string, a aggregate, values map[string]float64) {
	key := a.key()
	for _, p := range parents {
		k := fmt.Sprint(fieldOf(p, parentKey))
		if b := baseOf(p); b != nil {
			b.setAgg(key, values[k])
		}
	}
}

// aggregateByForeign 按外键分组做聚合：一次 SQL 拿到所有父对象的聚合值。
//
// 与 countByForeign 的差异：这里要把列名交给聚合函数，因此必须校验列名
// ——列名会直接拼进 SQL，不能让外部输入穿透。
func aggregateByForeign(conn db.Conn, table, fk string, parents []any, parentKey string, a aggregate) (map[string]float64, error) {
	keys, err := parentKeys(parents, parentKey)
	if err != nil || len(keys) == 0 {
		return map[string]float64{}, err
	}

	if !validColumnName(a.column) {
		return nil, fmt.Errorf("orm: invalid column name %q in With%s", a.column, titleCase(a.fn))
	}

	rows, err := db.Table(conn, table).
		Field(fk).
		Field(fmt.Sprintf(`%s(%s) AS "__agg"`, a.fn, quoteColumn(conn, a.column))).
		WhereIn(fk, keys).
		Group(fk).
		Select()
	if err != nil {
		return nil, err
	}

	out := make(map[string]float64, len(rows))
	for _, row := range rows {
		// 聚合结果可能是 NULL（组内全为 NULL），跳过而不是记 0
		if row["__agg"] == nil {
			continue
		}
		if v, ok := toFloat64OK(row["__agg"]); ok {
			out[fmt.Sprint(row[fk])] = v
		}
	}
	return out, nil
}

// validColumnName 校验列名只含字母、数字、下划线与点（用于 a.b 形式）。
//
// 列名会被拼进 SQL 的聚合函数里，占位符救不了它——所以必须白名单校验。
func validColumnName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}

// quoteColumn 给列名加引号（按方言）。
func quoteColumn(conn db.Conn, col string) string {
	if q, ok := conn.(interface{ QuoteIdent(string) string }); ok {
		return q.QuoteIdent(col)
	}
	return col
}

// titleCase 把 "SUM" 转成 "Sum"，用于错误信息里的方法名。
func titleCase(fn string) string {
	if fn == "" {
		return fn
	}
	return strings.ToUpper(fn[:1]) + strings.ToLower(fn[1:])
}

// toFloat64OK 把聚合结果转成 float64。
//
// PG 的 numeric 会以字符串或 []byte 形式返回（取决于驱动），
// 两种都要处理，否则「订单总额」会是 0。
func toFloat64OK(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int64:
		return float64(x), true
	case int32:
		return float64(x), true
	case int:
		return float64(x), true
	case []byte:
		return parseNumericString(string(x))
	case string:
		return parseNumericString(x)
	}
	return 0, false
}

// parseNumericString 解析 numeric 的字符串形式。
//
// PG 的 numeric 以文本传输（如 "1234.56"），个别驱动会在末尾带 CRLF，
// 所以先 TrimSpace。解析失败时不 panic，返回 false 让调用方跳过。
func parseNumericString(s string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0, false
	}
	return f, true
}
