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

	hidden   []string
	visible  []string
	appended []string
	with     []string
}

// Of 创建绑定到某个模型的查询入口。
func Of[T any](conn db.Conn) *Model[T] {
	var zero T
	mt := metaOf(reflect.TypeOf(zero))

	q := db.Table(conn, mt.Table)
	// 软删除模型默认只看未删除记录
	if mt.hasSoftDelete() {
		q = q.WhereNull(mt.SoftDelete)
	}
	return &Model[T]{conn: conn, q: q, meta: mt}
}

// WithTrashed 包含已被软删除的记录（对应 ThinkPHP 的 withTrashed）。
func (m *Model[T]) WithTrashed() *Model[T] {
	n := *m
	n.q = db.Table(m.conn, m.meta.Table)
	return &n
}

// OnlyTrashed 只查已被软删除的记录（对应 ThinkPHP 的 onlyTrashed）。
func (m *Model[T]) OnlyTrashed() *Model[T] {
	n := *m
	n.q = db.Table(m.conn, m.meta.Table).WhereNotNull(m.meta.SoftDelete)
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

// Order 添加排序。
func (m *Model[T]) Order(order string) *Model[T] {
	n := *m
	n.q = m.q.Order(order)
	return &n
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
//
// 预载会用「一次 IN 查询 + 分桶回填」替代逐条查询，避免 N+1。
// 目前支持单层关联；嵌套（"posts.comments"）留待后续。
func (m *Model[T]) With(names ...string) *Model[T] {
	n := *m
	n.with = append(append([]string{}, m.with...), names...)
	return &n
}

// ToSQL 返回当前查询生成的 SQL（对应 fetchSql）。
func (m *Model[T]) ToSQL() (string, []any) { return m.q.ToSQL() }

// Find 返回第一条记录，不存在时返回 (nil, nil)，与 ThinkPHP 的 find() 一致。
//
// 注意返回值是 *T 而不是 T：模型嵌入的 Base 需要知道「自己在哪」，
// 若按值返回，拷贝后的 Base.owner 会指向旧副本，Save() 就会改错对象。
// 这是 M0 的一个实质发现，见 docs/m0-review.md。
func (m *Model[T]) Find() (*T, error) {
	row, err := m.q.Limit(1).Find()
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, nil
	}

	v, err := m.decode(row)
	if err != nil {
		return nil, err
	}
	if err := m.applyWith([]*T{v}); err != nil {
		return nil, err
	}
	return v, nil
}

// Select 返回全部记录。
func (m *Model[T]) Select() ([]*T, error) {
	rows, err := m.q.FindAll()
	if err != nil {
		return nil, err
	}
	out := make([]*T, 0, len(rows))
	for _, row := range rows {
		v, err := m.decode(row)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}

	if err := m.applyWith(out); err != nil {
		return nil, err
	}
	return out, nil
}

// applyWith 批量预载关联。
func (m *Model[T]) applyWith(rows []*T) error {
	if len(m.with) == 0 {
		return nil
	}

	// 先校验关联名：即使结果为空也要报错，否则拼错名字永远发现不了
	var zero T
	mt := metaOf(reflect.TypeOf(zero))
	for _, name := range m.with {
		if strings.Contains(name, ".") {
			return fmt.Errorf("orm: nested with(%q) is not supported yet", name)
		}
		if _, ok := mt.Relations[strings.ToLower(name)]; !ok {
			return fmt.Errorf("orm: relation %q not found on %s", name, mt.Table)
		}
	}

	if len(rows) == 0 {
		return nil
	}
	parents := make([]any, len(rows))
	for i, r := range rows {
		parents[i] = r
	}

	first := reflect.ValueOf(rows[0])
	for _, name := range m.with {
		idx := mt.Relations[strings.ToLower(name)]

		out := first.Method(idx).Call(nil)
		desc, ok := out[0].Interface().(preloader)
		if !ok {
			return fmt.Errorf("orm: %q is not a preloadable relation", name)
		}
		if err := desc.preload(parents); err != nil {
			return err
		}
	}
	return nil
}

// Paginate 分页查询（对应 ThinkPHP 的 paginate）。
//
//	page, err := orm.Of[User](conn).Where("status", 1).Paginate(cur, 15)
//	page.WithContext(c.URL.Path, c.URL.Query())
//	return page.ToMap()   // 或 page.HTML()
func (m *Model[T]) Paginate(current, size int) (*paginate.Page[*T], error) {
	if current <= 0 {
		current = 1
	}
	if size <= 0 {
		size = 15
	}

	total, err := m.Count()
	if err != nil {
		return nil, err
	}

	items, err := m.Limit(size, (current-1)*size).Select()
	if err != nil {
		return nil, err
	}

	return paginate.New(items, total, current, size), nil
}

// Count 返回满足条件的行数。
func (m *Model[T]) Count() (int64, error) { return m.q.Count() }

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
		bindBase(rv, mt, m.conn, false, nil)
		b, _ := rv.Field(mt.BaseIndex).Addr().Interface().(*Base)
		return b.insert(rv, mt)
	}

	// 没有嵌入 Base 的模型也能插入，只是拿不到实例方法
	return (&Base{owner: ptr, conn: m.conn}).insert(rv, mt)
}

// Update 按主键更新整行。
func (m *Model[T]) Update(ptr *T) (int64, error) {
	if ptr == nil {
		return 0, errNilModel
	}
	rv := reflect.ValueOf(ptr).Elem()
	mt := metaOf(rv.Type())
	if mt.PKIndex < 0 {
		return 0, errNoPrimaryKey
	}
	pkVal := rv.Field(mt.PKIndex).Interface()
	data, err := extractData(rv, mt, true)
	if err != nil {
		return 0, err
	}
	return m.q.Table(mt.Table).Where(mt.PK, pkVal).Update(data)
}

// Delete 按主键删除。
func (m *Model[T]) Delete(ptr *T) (int64, error) {
	if ptr == nil {
		return 0, errNilModel
	}
	rv := reflect.ValueOf(ptr).Elem()
	mt := metaOf(rv.Type())
	if mt.PKIndex < 0 {
		return 0, errNoPrimaryKey
	}
	pkVal := rv.Field(mt.PKIndex).Interface()
	return m.q.Table(mt.Table).Where(mt.PK, pkVal).Delete()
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
	bindBase(rv, mt, m.conn, true, snapshot(rv, mt))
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

func bindBase(rv reflect.Value, mt *meta, conn db.Conn, exists bool, origin map[string]any) {
	if mt.BaseIndex < 0 {
		return
	}
	b, ok := rv.Field(mt.BaseIndex).Addr().Interface().(*Base)
	if !ok {
		return
	}
	b.owner = rv.Addr().Interface()
	b.conn = conn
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
				if parsed, err := time.Parse(time.RFC3339, t); err == nil {
					fv.Set(reflect.ValueOf(parsed))
				}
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
