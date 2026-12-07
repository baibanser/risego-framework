package orm

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/paginate"
)

// Model 是泛型 ActiveRecord 入口（对应 ThinkPHP 的模型静态调用）。
//
//	m := orm.Of[User](conn)
//	u, err := m.Where("id", 1).Find()
//	list, err := m.Where("status", 1).Order("id desc").Limit(10).Select()
//
// 链式方法返回新的 Model，与 db.Query 的写时复制语义一致。
type Model[T any] struct {
	conn db.Conn
	q    *db.Query
	meta *meta

	hidden    []string
	visible   []string
	appended  []string
	with      []string
	withCount []string
	withAggs  []aggregate

	scopeErr error // 范围方法缺失等错误，由执行方法抛出

	// 全局查询范围状态（见 globalscope.go）
	skipGlobal bool // 本次查询跳过全局范围
	globalDone bool // 全局范围已应用（防 Paginate 内部重复应用）
}

// Of 创建绑定到某个模型的查询入口。
func Of[T any](conn db.Conn) *Model[T] {
	var zero T
	mt := metaOf(reflect.TypeOf(zero))

	q := db.Table(conn, mt.Table)
	// 软删除模型默认只看未删除记录。用 SoftDeleteScope 打标记：
	// WithTrashed/OnlyTrashed 才能只动这一条条件，不丢链上其他条件。
	if mt.hasSoftDelete() {
		q = q.SoftDeleteScope(mt.SoftDelete)
	}
	return &Model[T]{conn: conn, q: q, meta: mt}
}

// WithTrashed 包含已被软删除的记录（对应 ThinkPHP 的 withTrashed）。
// 只移除软删除条件，链上已有的业务条件全部保留。
func (m *Model[T]) WithTrashed() *Model[T] {
	n := *m
	n.q = m.q.WithoutSoftDelete()
	return &n
}

// OnlyTrashed 只查已被软删除的记录（对应 ThinkPHP 的 onlyTrashed）。
// 只反转软删除条件（IS NULL → IS NOT NULL），链上已有的业务条件全部保留。
func (m *Model[T]) OnlyTrashed() *Model[T] {
	n := *m
	n.q = m.q.OnlySoftDelete()
	return &n
}

// Table 覆盖表名（对应模型里的 $table 属性）。
func (m *Model[T]) Table(name string) *Model[T] {
	n := *m
	n.q = m.q.Table(name)
	return &n
}

// WithContext 绑定查询 ctx。
func (m *Model[T]) WithContext(ctx context.Context) *Model[T] {
	n := *m
	n.q = m.q.WithContext(ctx)
	return &n
}

// Where 添加 AND 条件。
func (m *Model[T]) Where(field any, args ...any) *Model[T] {
	n := *m
	n.q = m.q.Where(field, args...)
	return &n
}

// WhereOr 添加 OR 条件。
func (m *Model[T]) WhereOr(field any, args ...any) *Model[T] {
	n := *m
	n.q = m.q.WhereOr(field, args...)
	return &n
}

// WhereXor 添加 XOR 条件（对应 TP 的 whereXor）。
func (m *Model[T]) WhereXor(field any, args ...any) *Model[T] {
	n := *m
	n.q = m.q.WhereXor(field, args...)
	return &n
}

// WhereIn 添加 IN 条件。
func (m *Model[T]) WhereIn(field string, values any) *Model[T] {
	n := *m
	n.q = m.q.WhereIn(field, values)
	return &n
}

// WhereNull 添加 IS NULL 条件。
func (m *Model[T]) WhereNull(field string) *Model[T] {
	n := *m
	n.q = m.q.WhereNull(field)
	return &n
}

// WhereRaw 添加原生条件。
func (m *Model[T]) WhereRaw(sql string, args ...any) *Model[T] {
	n := *m
	n.q = m.q.WhereRaw(sql, args...)
	return &n
}

// WhereGroup 用括号包裹一组条件。
func (m *Model[T]) WhereGroup(fn func(*db.Cond)) *Model[T] {
	n := *m
	n.q = m.q.WhereGroup(fn)
	return &n
}

// Field 指定查询字段。
func (m *Model[T]) Field(fields ...string) *Model[T] {
	n := *m
	n.q = m.q.Field(fields...)
	return &n
}

// Alias 设置表别名（对应 ThinkPHP 的 alias()）。
//
// 需要 JOIN 时用得上：别名让字段限定清晰，也能避免同名列歧义。
func (m *Model[T]) Alias(alias string) *Model[T] {
	n := *m
	n.q = m.q.Alias(alias)
	return &n
}

// Join 添加 INNER JOIN。
func (m *Model[T]) Join(table, on string) *Model[T] {
	n := *m
	n.q = m.q.Join(table, on)
	return &n
}

// LeftJoin 添加 LEFT JOIN。
func (m *Model[T]) LeftJoin(table, on string) *Model[T] {
	n := *m
	n.q = m.q.LeftJoin(table, on)
	return &n
}

// RightJoin 添加 RIGHT JOIN。
func (m *Model[T]) RightJoin(table, on string) *Model[T] {
	n := *m
	n.q = m.q.RightJoin(table, on)
	return &n
}

// WhereNotIn 添加 NOT IN 条件。
func (m *Model[T]) WhereNotIn(field string, values any) *Model[T] {
	n := *m
	n.q = m.q.WhereNotIn(field, values)
	return &n
}

// WhereNotNull 添加 IS NOT NULL 条件。
func (m *Model[T]) WhereNotNull(field string) *Model[T] {
	n := *m
	n.q = m.q.WhereNotNull(field)
	return &n
}

// WhereLike 添加 LIKE 条件。
func (m *Model[T]) WhereLike(field, pattern string) *Model[T] {
	n := *m
	n.q = m.q.WhereLike(field, pattern)
	return &n
}

// WhereBetween 添加 BETWEEN 条件。
func (m *Model[T]) WhereBetween(field string, from, to any) *Model[T] {
	n := *m
	n.q = m.q.WhereBetween(field, from, to)
	return &n
}

// WhereColumn 添加字段间比较条件。
func (m *Model[T]) WhereColumn(a, op, b string) *Model[T] {
	n := *m
	n.q = m.q.WhereColumn(a, op, b)
	return &n
}

// WhereTime 按时间范围过滤（today / yesterday / week / month / year）。
func (m *Model[T]) WhereTime(field, rule string) *Model[T] {
	n := *m
	n.q = m.q.WhereTime(field, rule)
	return &n
}

// Group 添加 GROUP BY。
func (m *Model[T]) Group(fields ...string) *Model[T] {
	n := *m
	n.q = m.q.Group(fields...)
	return &n
}

// Having 添加 HAVING 条件。
func (m *Model[T]) Having(field any, args ...any) *Model[T] {
	n := *m
	n.q = m.q.Having(field, args...)
	return &n
}

// Distinct 开启去重。
func (m *Model[T]) Distinct(on ...bool) *Model[T] {
	n := *m
	n.q = m.q.Distinct(on...)
	return &n
}

// Lock 添加行锁（SELECT ... FOR UPDATE）。
func (m *Model[T]) Lock(on ...bool) *Model[T] {
	n := *m
	n.q = m.q.Lock(on...)
	return &n
}

// Order 添加排序。
func (m *Model[T]) Order(order string) *Model[T] {
	n := *m
	n.q = m.q.Order(order)
	return &n
}

// Page 按页码分页。
func (m *Model[T]) Page(page, listRows int) *Model[T] {
	n := *m
	n.q = m.q.Page(page, listRows)
	return &n
}

// Sum 返回字段求和；同时应用当前条件。
//
// 与 Select/Count 一样走 prepareQuery：范围方法拼错名时在这里报错，
// 而不是丢掉范围条件静默执行。
func (m *Model[T]) Sum(field string) (float64, error) {
	mq, err := m.prepareQuery()
	if err != nil {
		return 0, err
	}
	return mq.q.Sum(field)
}

// Min 返回字段最小值。
func (m *Model[T]) Min(field string) (any, error) {
	mq, err := m.prepareQuery()
	if err != nil {
		return nil, err
	}
	return mq.q.Min(field)
}

// Max 返回字段最大值。
func (m *Model[T]) Max(field string) (any, error) {
	mq, err := m.prepareQuery()
	if err != nil {
		return nil, err
	}
	return mq.q.Max(field)
}

// Avg 返回字段平均值。
func (m *Model[T]) Avg(field string) (float64, error) {
	mq, err := m.prepareQuery()
	if err != nil {
		return 0, err
	}
	return mq.q.Avg(field)
}

// Column 返回单列的值切片；传 key 时返回 map[key]value。
func (m *Model[T]) Column(field string, key ...string) (any, error) {
	mq, err := m.prepareQuery()
	if err != nil {
		return nil, err
	}
	return mq.q.Column(field, key...)
}

// SetInc 字段原子自增。
//
// 写入方法不应用全局查询范围（那是查询语义），但必须检查范围错误：
// scope 拼错名时条件没加上，带着 scopeErr 继续执行会变成无 WHERE 的全表写入。
func (m *Model[T]) SetInc(field string, step ...any) (int64, error) {
	if err := m.checkScopeErr(); err != nil {
		return 0, err
	}
	return m.q.SetInc(field, step...)
}

// SetDec 字段原子自减。
func (m *Model[T]) SetDec(field string, step ...any) (int64, error) {
	if err := m.checkScopeErr(); err != nil {
		return 0, err
	}
	return m.q.SetDec(field, step...)
}

// Limit 设置条数。
func (m *Model[T]) Limit(limit int, offset ...int) *Model[T] {
	n := *m
	n.q = m.q.Limit(limit, offset...)
	return &n
}

// Offset 设置偏移。
func (m *Model[T]) Offset(offset int) *Model[T] {
	n := *m
	n.q = m.q.Offset(offset)
	return &n
}

// Hidden 指定输出时隐藏的列（对应 ThinkPHP 的 hidden()）。
func (m *Model[T]) Hidden(columns ...string) *Model[T] {
	n := *m
	n.hidden = append(append([]string{}, m.hidden...), columns...)
	return &n
}

// Visible 指定输出时只保留的列（对应 ThinkPHP 的 visible()）。
func (m *Model[T]) Visible(columns ...string) *Model[T] {
	n := *m
	n.visible = append(append([]string{}, m.visible...), columns...)
	return &n
}

// Append 指定输出时追加的虚拟字段（对应 ThinkPHP 的 append()）。
func (m *Model[T]) Append(columns ...string) *Model[T] {
	n := *m
	n.appended = append(append([]string{}, m.appended...), columns...)
	return &n
}

// With 预载关联（对应 ThinkPHP 的 with()）。
//
//	orm.Of[User](conn).With("posts").Select()
//	orm.Of[User](conn).With("posts.comments").Select()   // 嵌套
//
// 预载用「一次 IN 查询 + 分桶回填」替代逐条查询，避免 N+1。
func (m *Model[T]) With(names ...string) *Model[T] {
	n := *m
	n.with = append(append([]string{}, m.with...), names...)
	return &n
}

// WithCount 统计关联条数，结果写入 `关联名_count`（对应 ThinkPHP 的 withCount）。
//
//	orm.Of[User](conn).WithCount("posts").Select()
//	u.RelationCount("posts")   // 条数
//	u.ToMap()["posts_count"] // 输出时自动带上
func (m *Model[T]) WithCount(names ...string) *Model[T] {
	n := *m
	n.withCount = append(append([]string{}, m.withCount...), names...)
	return &n
}

// ToSQL 返回当前查询生成的 SQL（对应 fetchSql）。
func (m *Model[T]) ToSQL() (string, []any) {
	if mq, err := m.prepareQuery(); err == nil {
		return mq.q.ToSQL()
	}
	return m.q.ToSQL()
}

// Count 返回满足条件的行数。
func (m *Model[T]) Count() (int64, error) {
	mq, err := m.prepareQuery()
	if err != nil {
		return 0, err
	}
	return mq.q.Count()
}

// Paginate 分页查询（对应 ThinkPHP 的 paginate）。
//
//	page, err := orm.Of[User](conn).Where("status", 1).Paginate(cur, 15)
//	page.WithContext(c.URL.Path, c.URL.Query())
//	return page.ToMap()   // 或 page.HTML()
func (m *Model[T]) Paginate(current, size int) (*paginate.Page[*T], error) {
	mq, err := m.prepareQuery()
	if err != nil {
		return nil, err
	}
	if current <= 0 {
		current = 1
	}
	if size <= 0 {
		size = 15
	}

	total, err := mq.Count()
	if err != nil {
		return nil, err
	}

	items, err := mq.Limit(size, (current-1)*size).Select()
	if err != nil {
		return nil, err
	}

	return paginate.New(items, total, current, size), nil
}

// Create 插入一条记录并回填主键。
//
// 与实例方法 Save() 走同一条路径，因此模型事件（before_insert 等）同样会触发。
func (m *Model[T]) Create(ptr *T) error {
	if ptr == nil {
		return errNilModel
	}

	rv := reflect.ValueOf(ptr).Elem()
	mt := metaOf(rv.Type())

	if mt.BaseIndex >= 0 {
		bindBase(rv, mt, m.conn, false, nil, m.q.Context())
		b, _ := rv.Field(mt.BaseIndex).Addr().Interface().(*Base)
		return b.insert(rv, mt)
	}

	// 没有嵌入 Base 的模型也能插入，只是拿不到实例方法
	return (&Base{owner: ptr, conn: m.conn, ctx: m.q.Context()}).insert(rv, mt)
}

// Find 返回第一条记录，不存在时返回 (nil, nil)，与 ThinkPHP 的 find() 一致。
//
// 注意返回值是 *T 而不是 T：模型嵌入的 Base 需要知道「自己在哪」，
// 若按值返回，拷贝后的 Base.owner 会指向旧副本，Save() 就会改错对象。
// 这是 M0 的一个实质发现，见 docs/m0-review.md。
func (m *Model[T]) Find() (*T, error) {
	mq, err := m.prepareQuery()
	if err != nil {
		return nil, err
	}
	row, err := mq.q.Limit(1).Find()
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, nil
	}

	v, err := mq.decode(row)
	if err != nil {
		return nil, err
	}
	if err := mq.applyWith([]*T{v}); err != nil {
		return nil, err
	}
	return v, nil
}

// Select 返回全部记录。
func (m *Model[T]) Select() ([]*T, error) {
	// 范围方法名拼错时，链式调用没法就地返回错误，
	// 因此在这里（真正执行 SQL 的地方）统一检查一次。
	mq, err := m.prepareQuery()
	if err != nil {
		return nil, err
	}

	rows, err := mq.q.Select()
	if err != nil {
		return nil, err
	}
	out := make([]*T, 0, len(rows))
	for _, row := range rows {
		v, err := mq.decode(row)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}

	if err := mq.applyWith(out); err != nil {
		return nil, err
	}
	return out, nil
}

// Get 返回数据集（对应 ThinkPHP 的 all() / select() 的 Collection 形态）。
//
// 与 Select 的区别只在返回类型：Select 返回 []*T（可当普通切片用），
// Get 返回 Collection[T]（额外提供 Filter/Pluck/GroupBy 等链式加工）。
// 两者数据完全一致，按用途挑一个即可。
func (m *Model[T]) Get() (Collection[T], error) {
	items, err := m.Select()
	if err != nil {
		return nil, err
	}
	return Collection[T](items), nil
}

type withNode struct {
	name     string
	children []*withNode
}

// applyWith 批量预载关联（含嵌套）并统计条数。
func (m *Model[T]) applyWith(rows []*T) error {
	if len(m.with) == 0 && len(m.withCount) == 0 && len(m.withAggs) == 0 {
		return nil
	}

	var zero T
	mt := metaOf(reflect.TypeOf(zero))

	nodes, err := parseWith(m.with, mt)
	if err != nil {
		return err
	}

	// 关联名必须存在——即使结果为空也要报错，否则拼错名字永远发现不了
	for _, name := range m.withCount {
		if _, ok := mt.Relations[strings.ToLower(name)]; !ok {
			return fmt.Errorf("orm: relation %q not found on %s", name, mt.Table)
		}
	}
	for _, a := range m.withAggs {
		if _, ok := mt.Relations[strings.ToLower(a.relation)]; !ok {
			return fmt.Errorf("orm: relation %q not found on %s", a.relation, mt.Table)
		}
	}

	if len(rows) == 0 {
		return nil
	}

	parents := make([]any, len(rows))
	for i, r := range rows {
		parents[i] = r
	}

	for _, node := range nodes {
		if err := preloadNode(parents, node); err != nil {
			return err
		}
	}

	for _, name := range m.withCount {
		if err := countNode(parents, strings.ToLower(name)); err != nil {
			return err
		}
	}

	for _, a := range m.withAggs {
		if err := aggregateNode(parents, a); err != nil {
			return err
		}
	}
	return nil
}

// aggregateNode 对一个关联做聚合并写回父对象。
func aggregateNode(rows []any, a aggregate) error {
	if len(rows) == 0 {
		return nil
	}

	desc, _, err := relationOf(rows[0], strings.ToLower(a.relation))
	if err != nil {
		return err
	}

	ag, ok := desc.(aggregator)
	if !ok {
		return fmt.Errorf("orm: with%s(%q) is not supported for this relation type "+
			"(only HasMany / BelongsToMany / HasManyThrough / MorphMany support aggregates)",
			titleCase(a.fn), a.relation)
	}
	return ag.aggregateInto(rows, a)
}

// aggregator 是关联描述符的内部协议：批量聚合并写回父对象。
//
// 只有「一对多」形态的关联才有意义（HasMany / BelongsToMany /
// HasManyThrough / MorphMany）；一对一与从属关联的聚合等同于取单条记录的
// 那个字段，直接读预载结果更清楚，因此不实现该接口。
type aggregator interface {
	aggregateInto(parents []any, a aggregate) error
}

// parseWith 把 ["posts.comments", "profile"] 解析成树。
func parseWith(names []string, mt *meta) ([]*withNode, error) {
	root := &withNode{}

	for _, raw := range names {
		cur := root
		for _, part := range strings.Split(raw, ".") {
			part = strings.ToLower(strings.TrimSpace(part))
			if part == "" {
				return nil, fmt.Errorf("orm: invalid with(%q)", raw)
			}

			var next *withNode
			for _, c := range cur.children {
				if c.name == part {
					next = c
					break
				}
			}
			if next == nil {
				next = &withNode{name: part}
				cur.children = append(cur.children, next)
			}
			cur = next
		}
	}

	for _, c := range root.children {
		if _, ok := mt.Relations[c.name]; !ok {
			return nil, fmt.Errorf("orm: relation %q not found on %s", c.name, mt.Table)
		}
	}
	return root.children, nil
}

// preloadNode 对同一层父对象预载一个关联，再递归处理嵌套层。
func preloadNode(rows []any, node *withNode) error {
	if len(rows) == 0 {
		return nil
	}

	desc, mt, err := relationOf(rows[0], node.name)
	if err != nil {
		return err
	}
	_ = mt

	if err := desc.preload(rows); err != nil {
		return err
	}
	if len(node.children) == 0 {
		return nil
	}

	// 收集已加载的子对象，作为下一层的父对象
	var next []any
	for _, p := range rows {
		b := baseOf(p)
		if b == nil {
			continue
		}
		v, ok := b.relation(node.name)
		if !ok {
			continue
		}
		next = append(next, flattenRelation(v)...)
	}
	if len(next) == 0 {
		return nil
	}

	for _, child := range node.children {
		if err := preloadNode(next, child); err != nil {
			return err
		}
	}
	return nil
}

// countNode 统计某一关联的条数并写回父对象。
func countNode(rows []any, name string) error {
	if len(rows) == 0 {
		return nil
	}

	desc, _, err := relationOf(rows[0], name)
	if err != nil {
		return err
	}

	c, ok := desc.(counter)
	if !ok {
		return fmt.Errorf("orm: withCount(%q) is not supported for this relation type", name)
	}
	return c.countInto(rows, name)
}

// relationOf 从父对象上取关联系描述符。
func relationOf(parent any, name string) (preloader, *meta, error) {
	rv := reflect.ValueOf(parent)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return nil, nil, fmt.Errorf("orm: parent must be a non-nil pointer")
	}

	mt := metaOf(rv.Elem().Type())
	idx, ok := mt.Relations[name]
	if !ok {
		return nil, nil, fmt.Errorf("orm: relation %q not found on %s", name, mt.Table)
	}

	out := rv.Method(idx).Call(nil)
	desc, ok := out[0].Interface().(preloader)
	if !ok {
		return nil, nil, fmt.Errorf("orm: %q is not a preloadable relation", name)
	}
	return desc, mt, nil
}

// flattenRelation 把关联值展开成对象列表。
func flattenRelation(v any) []any {
	if v == nil {
		return nil
	}

	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		out := make([]any, 0, rv.Len())
		for i := range rv.Len() {
			item := rv.Index(i)
			if item.Kind() == reflect.Pointer && item.IsNil() {
				continue
			}
			out = append(out, item.Interface())
		}
		return out
	case reflect.Pointer:
		if rv.IsNil() {
			return nil
		}
		return []any{v}
	}
	return nil
}

// decode 把一行数据解码成 *T，应用类型转换与输出配置。
func (m *Model[T]) decode(row map[string]any) (*T, error) {
	v := new(T)
	rv := reflect.ValueOf(v).Elem()
	mt := metaOf(rv.Type())

	for col, val := range row {
		idx, ok := mt.ColIndex[col]
		if !ok {
			continue
		}
		f := mt.Fields[idx]
		fv := rv.Field(f.Index)

		if f.Cast != "" {
			handled, err := castDecode(f.Cast, val, fv)
			if handled {
				if err != nil {
					return nil, fmt.Errorf("orm: decode %s: %w", col, err)
				}
				continue
			}
		}
		if err := setField(fv, val); err != nil {
			return nil, fmt.Errorf("orm: decode %s: %w", col, err)
		}
	}

	// 快照必须取自「解码后的结构体字段」，而不是原始行：
	// 原始行里是 int64，字段可能是 int，类型不一致会让脏检查误判为"每次都变了"。
	bindBase(rv, mt, m.conn, true, snapshot(rv, mt), m.q.Context())
	m.applyOutput(rv, mt)
	return v, nil
}

// applyOutput 把查询级 hidden/visible/append 配置挂到模型实例上。
func (m *Model[T]) applyOutput(rv reflect.Value, mt *meta) {
	if mt.BaseIndex < 0 {
		return
	}
	b, ok := rv.Field(mt.BaseIndex).Addr().Interface().(*Base)
	if !ok {
		return
	}
	b.Hidden(m.hidden...)
	b.Visible(m.visible...)
	b.Append(m.appended...)
}

func bindBase(rv reflect.Value, mt *meta, conn db.Conn, exists bool, origin map[string]any, ctx context.Context) {
	if mt.BaseIndex < 0 {
		return
	}
	b, ok := rv.Field(mt.BaseIndex).Addr().Interface().(*Base)
	if !ok {
		return
	}
	b.owner = rv.Addr().Interface()
	b.conn = conn
	b.ctx = ctx
	b.exists = exists
	b.origin = origin
}

func extractData(rv reflect.Value, mt *meta, skipPK bool) (map[string]any, error) {
	data := make(map[string]any, len(mt.Fields))
	for _, f := range mt.Fields {
		if skipPK && f.PK {
			continue
		}
		encoded, err := encodeField(f, rv)
		if err != nil {
			return nil, err
		}
		data[f.Column] = encoded
	}
	return data, nil
}

func setField(fv reflect.Value, val any) error {
	// 指针目标：数据库里的 NULL 与 Go 的零值语义不同，
	// 可空列生成 *T 才能区分「没有值」和「值是 0/空串」。
	if fv.Kind() == reflect.Ptr {
		return setPtr(fv, val)
	}

	if val == nil {
		fv.SetZero()
		return nil
	}

	switch fv.Kind() {
	case reflect.String:
		fv.SetString(toString(val))
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		fv.SetInt(toInt64(val))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		fv.SetUint(uint64(toInt64(val)))
	case reflect.Float32, reflect.Float64:
		fv.SetFloat(toFloat64(val))
	case reflect.Bool:
		fv.SetBool(toBool(val))
	default:
		if fv.Type() == timeType {
			switch t := val.(type) {
			case time.Time:
				fv.Set(reflect.ValueOf(t))
			case string:
				parsed, err := time.Parse(time.RFC3339, t)
				if err != nil {
					// 静默置零会让「时间列悄悄变成零值」无从排查——
					// 走 decode 的统一错误通道。
					return fmt.Errorf("orm: 时间值 %q 不是 RFC3339 格式: %w", t, err)
				}
				fv.Set(reflect.ValueOf(parsed))
			default:
				return fmt.Errorf("orm: 时间列不支持的值类型 %T", val)
			}
			return nil
		}
		// 同类型直接赋值（例如从 JSON body 解码而来）
		rv := reflect.ValueOf(val)
		if rv.Type().AssignableTo(fv.Type()) {
			fv.Set(rv)
			return nil
		}
		return fmt.Errorf("orm: cannot assign %T to %s", val, fv.Type())
	}
	return nil
}

// setPtr 填充指针目标：nil 保持 nil，非 nil 时分配新值再递归填充。
//
// 可空列之所以要生成 *T，是因为数据库的 NULL 与 Go 的零值语义不同：
// status=0 和 status 未设置是两件事，用值类型就分不出来了。
func setPtr(fv reflect.Value, val any) error {
	if val == nil {
		fv.SetZero()
		return nil
	}

	rv := reflect.ValueOf(val)
	if rv.Type().AssignableTo(fv.Type()) {
		fv.Set(rv)
		return nil
	}

	elem := reflect.New(fv.Type().Elem())
	if err := setField(elem.Elem(), val); err != nil {
		return err
	}
	fv.Set(elem)
	return nil
}

func toString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	}
	return reflect.ValueOf(v).String()
}

func toInt64(v any) int64 {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return int64(rv.Uint())
	case reflect.Float32, reflect.Float64:
		return int64(rv.Float())
	}
	return 0
}

func toFloat64(v any) float64 {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Float32, reflect.Float64:
		return rv.Float()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int())
	}
	return 0
}

func toBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int64:
		return x != 0
	case float64:
		return x != 0
	}
	return false
}
