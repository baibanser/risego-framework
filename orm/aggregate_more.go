package orm

import (
	"fmt"

	"github.com/baibanser/risego-framework/db"
)

// 本文件实现各关联类型的 aggregateInto。
//
// 一对多（HasMany / MorphMany）与多对多（BelongsToMany / HasManyThrough）
// 的 SQL 形态不同：
//
//	HasMany         SELECT fk, SUM(col) FROM child GROUP BY fk
//	BelongsToMany   SELECT p.local, SUM(c.col) FROM child c
//	                  JOIN pivot p ON p.foreign = c.pk GROUP BY p.local
//
// 中间表存在时不能复用一对多的查询，否则聚合会把「中间表的多行」
// 当成子表的多行，结果偏大——这类错误很难从数字上看出来。

// aggregateInto 汇总一对多关联（HasMany）。
func (r *HasMany[T]) aggregateInto(parents []any, a aggregate) error {
	values, err := aggregateByForeign(r.conn, r.childTable, r.fk, parents, r.parentKey, a)
	if err != nil {
		return err
	}
	attachAggregates(parents, r.parentKey, a, values)
	return nil
}

// aggregateInto 汇总多态一对多关联（MorphMany）。
func (r *MorphMany[T]) aggregateInto(parents []any, a aggregate) error {
	values, err := aggregateByMorph(r.conn, r.childTable, r.fk, r.morphTypeCol, r.morphValue, parents, r.parentKey, a)
	if err != nil {
		return err
	}
	attachAggregates(parents, r.parentKey, a, values)
	return nil
}

// aggregateInto 汇总多对多关联（BelongsToMany），需要 join 中间表。
func (r *BelongsToMany[T]) aggregateInto(parents []any, a aggregate) error {
	values, err := aggregateByPivot(r.conn, r.childTable, r.pivotTable, r.pivotForeign, r.pivotLocal,
		parents, r.parentKey, a)
	if err != nil {
		return err
	}
	attachAggregates(parents, r.parentKey, a, values)
	return nil
}

// aggregateInto 汇总通过关联（HasManyThrough），需要 join 中间表。
func (r *HasManyThrough[T]) aggregateInto(parents []any, a aggregate) error {
	values, err := aggregateByThrough(r.conn, r.childTable, r.throughTable,
		r.throughForeignKey, r.throughLocalKey, parents, r.parentKey, a)
	if err != nil {
		return err
	}
	attachAggregates(parents, r.parentKey, a, values)
	return nil
}

// aggregateByMorph 按多态外键分组聚合。
//
// 与 aggregateByForeign 的差别只在多一个 morph type 过滤——
// 不加这个条件会把「可评论对象」里所有类型的计数混在一起。
func aggregateByMorph(conn db.Conn, table, fk, typeCol, typeVal string,
	parents []any, parentKey string, a aggregate) (map[string]float64, error) {

	keys, err := parentKeys(parents, parentKey)
	if err != nil || len(keys) == 0 {
		return map[string]float64{}, err
	}
	if !validColumnName(a.column) {
		return nil, fmt.Errorf("orm: invalid column name %q", a.column)
	}

	rows, err := db.Table(conn, table).
		Field(fk).
		Field(fmt.Sprintf(`%s(%s) AS "__agg"`, a.fn, quoteColumn(conn, a.column))).
		WhereIn(fk, keys).
		Where(typeCol, typeVal).
		Group(fk).
		Select()
	if err != nil {
		return nil, err
	}
	return collectAgg(rows, fk), nil
}

// aggregateByPivot 按中间表分组聚合。
//
// parentKey 是父对象上参与关联的列（通常是 id），
// pivotLocal 是中间表里指向父的列。
func aggregateByPivot(conn db.Conn, childTable, pivotTable, pivotForeign, pivotLocal string,
	parents []any, parentKey string, a aggregate) (map[string]float64, error) {

	keys, err := parentKeys(parents, parentKey)
	if err != nil || len(keys) == 0 {
		return map[string]float64{}, err
	}
	if !validColumnName(a.column) {
		return nil, fmt.Errorf("orm: invalid column name %q", a.column)
	}

	// 子表主键按约定是 id（与框架其他部分一致）
	childPK := "id"

	rows, err := db.Table(conn, childTable+" AS c").
		Field("p."+quoteColumn(conn, pivotLocal)).
		Field(fmt.Sprintf(`%s(%s) AS "__agg"`, a.fn, quoteColumn(conn, "c."+a.column))).
		Join(pivotTable+" AS p", fmt.Sprintf(`p.%s = c.%s`,
			quoteColumn(conn, pivotForeign), quoteColumn(conn, childPK))).
		WhereIn("p."+pivotLocal, keys).
		Group("p." + pivotLocal).
		Select()
	if err != nil {
		return nil, err
	}
	return collectAgg(rows, pivotLocal), nil
}

// aggregateByThrough 按中间表分组聚合（HasManyThrough）。
func aggregateByThrough(conn db.Conn, childTable, throughTable, throughForeignKey, throughLocalKey string,
	parents []any, parentKey string, a aggregate) (map[string]float64, error) {

	keys, err := parentKeys(parents, parentKey)
	if err != nil || len(keys) == 0 {
		return map[string]float64{}, err
	}
	if !validColumnName(a.column) {
		return nil, fmt.Errorf("orm: invalid column name %q", a.column)
	}

	throughPK := "id"

	rows, err := db.Table(conn, childTable+" AS c").
		Field("t."+quoteColumn(conn, throughLocalKey)).
		Field(fmt.Sprintf(`%s(%s) AS "__agg"`, a.fn, quoteColumn(conn, "c."+a.column))).
		Join(throughTable+" AS t", fmt.Sprintf(`t.%s = c.%s`,
			quoteColumn(conn, throughPK), quoteColumn(conn, throughForeignKey))).
		WhereIn("t."+throughLocalKey, keys).
		Group("t." + throughLocalKey).
		Select()
	if err != nil {
		return nil, err
	}
	return collectAgg(rows, throughLocalKey), nil
}

// collectAgg 把查询结果整理成「分组键 → 聚合值」。
//
// 先按精确键取，取不到再按大小写不敏感匹配——PG 会把未加引号的
// 别名折叠成小写，而表名可能来自结构体字段的驼峰写法。
func collectAgg(rows []map[string]any, keyCol string) map[string]float64 {
	out := make(map[string]float64, len(rows))
	for _, row := range rows {
		raw, ok := row[keyCol]
		if !ok {
			// 别名被子查询/驱动改写，退化为遍历找同名（忽略大小写）
			for k, v := range row {
				if equalFoldASCII(k, keyCol) {
					raw, ok = v, true
					break
				}
			}
		}
		if !ok || raw == nil || row["__agg"] == nil {
			continue
		}
		if v, ok := toFloat64OK(row["__agg"]); ok {
			out[fmt.Sprint(raw)] = v
		}
	}
	return out
}

// equalFoldASCII 是大小写不敏感的等值比较（仅 ASCII）。
func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}
