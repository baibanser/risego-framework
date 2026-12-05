package orm

import (
	"context"
	"reflect"
	"time"

	"github.com/baibanser/risego-framework/db"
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
	return decodeInto[T](row, m.conn, true), nil
}

// Select 返回全部记录。
func (m *Model[T]) Select() ([]*T, error) {
	rows, err := m.q.FindAll()
	if err != nil {
		return nil, err
	}
	out := make([]*T, 0, len(rows))
	for _, row := range rows {
		out = append(out, decodeInto[T](row, m.conn, true))
	}
	return out, nil
}

// Count 返回满足条件的行数。
func (m *Model[T]) Count() (int64, error) { return m.q.Count() }

// Create 插入一条记录并回填主键。
func (m *Model[T]) Create(ptr *T) error {
	if ptr == nil {
		return errNilModel
	}
	rv := reflect.ValueOf(ptr).Elem()
	mt := metaOf(rv.Type())

	// 自动时间戳
	now := time.Now()
	setTimeField(rv, mt.CreatedIndex, now)
	setTimeField(rv, mt.UpdatedIndex, now)

	data := extractData(rv, mt, false)
	if mt.PKIndex >= 0 && rv.Field(mt.PKIndex).IsZero() {
		delete(data, mt.PK)
	}

	id, err := m.q.Table(mt.Table).InsertGetID(data, mt.PK)
	if err != nil {
		return err
	}
	if mt.PKIndex >= 0 && rv.Field(mt.PKIndex).IsZero() {
		setField(rv.Field(mt.PKIndex), id)
	}
	bindBase(rv, mt, m.conn, true, snapshot(rv, mt))
	return nil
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
	data := extractData(rv, mt, true)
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

// decodeInto 把一行数据解码成 *T，并绑定嵌入的 Base。
func decodeInto[T any](row map[string]any, conn db.Conn, exists bool) *T {
	v := new(T)
	rv := reflect.ValueOf(v).Elem()
	mt := metaOf(rv.Type())

	for col, val := range row {
		idx, ok := mt.ColIndex[col]
		if !ok {
			continue
		}
		setField(rv.Field(mt.Fields[idx].Index), val)
	}

	// 快照必须取自「解码后的结构体字段」，而不是原始行：
	// 原始行里是 int64，字段可能是 int，类型不一致会让脏检查误判为"每次都变了"。
	bindBase(rv, mt, conn, exists, snapshot(rv, mt))
	return v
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

func extractData(rv reflect.Value, mt *meta, skipPK bool) map[string]any {
	data := make(map[string]any, len(mt.Fields))
	for _, f := range mt.Fields {
		if skipPK && f.PK {
			continue
		}
		data[f.Column] = rv.Field(f.Index).Interface()
	}
	return data
}

func setField(fv reflect.Value, val any) {
	if val == nil {
		fv.SetZero()
		return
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
		}
	}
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
