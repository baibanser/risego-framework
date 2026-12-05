package orm

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/baibanser/risego-framework/db"
)

// preloader 是关联描述符的内部协议。
//
// 框架在预载时不需要知道具体的关联类型：只要拿到描述符，
// 把「父对象列表」交给它，它自己会完成一次批量查询 + 分桶回填。
type preloader interface {
	preload(parents []any) error
}

// RelationKind 是关联类型。
type RelationKind string

// 支持的关联类型。
const (
	KindHasOne    RelationKind = "has_one"
	KindHasMany   RelationKind = "has_many"
	KindBelongsTo RelationKind = "belongs_to"
)

// relationCore 是所有关联描述符的公共部分。
type relationCore struct {
	name  string
	kind  RelationKind
	owner any
	conn  db.Conn

	fk         string // 子表/对端表上的关联列
	lk         string // 本表的关联列
	parentKey  string // 父对象上用于取值的列
	childTable string
}

// Name 返回关联名（小写，用于 With 与缓存）。
func (r *relationCore) Name() string { return r.name }

// Kind 返回关联类型。
func (r *relationCore) Kind() RelationKind { return r.kind }

// localValue 取父对象上用于匹配的列值。
//
// 一对多：父表取主键（id），子表按外键匹配；
// 从属：父表取外键（user_id），对端表按主键匹配。
// 这两者的方向相反，必须分开记，否则只能用数据碰巧对上来掩盖。
func (r *relationCore) localValue(parent any) any {
	return fieldOf(parent, r.parentKey)
}

// cache 把预载结果写回父对象。
func (r *relationCore) cache(parent any, v any) {
	if b := baseOf(parent); b != nil {
		b.setRelation(r.name, v)
	}
}

// HasMany 声明一对多关联。
//
//	func (u *User) Posts() *orm.HasMany[Post] {
//	    return orm.HasManyOf[Post](u, "posts", "user_id", "id")
//	}
//
//	user.Posts().Get()                      // 惰性加载
//	orm.Of[User](conn).With("posts").Select() // 预载（一次查询）
type HasMany[T any] struct{ relationCore }

// HasManyOf 创建一对多关联描述符。
func HasManyOf[T any](owner any, name, foreignKey, localKey string) *HasMany[T] {
	return &HasMany[T]{newCore(owner, name, KindHasMany, foreignKey, localKey)}
}

// Get 返回关联的子记录。已预载时直接读缓存，不再查询。
func (r *HasMany[T]) Get() ([]*T, error) {
	if b := baseOf(r.owner); b != nil {
		if v, ok := b.relation(r.name); ok {
			if list, ok := v.([]*T); ok {
				return list, nil
			}
		}
	}

	v := r.localValue(r.owner)
	if v == nil {
		return []*T{}, nil
	}

	list, err := Of[T](r.conn).Where(r.fk, v).Select()
	if err != nil {
		return nil, err
	}
	r.cache(r.owner, list)
	return list, nil
}

// preload 批量加载：一次 IN 查询 + 分桶回填，避免 N+1。
func (r *HasMany[T]) preload(parents []any) error {
	var keys []any
	seen := make(map[string]bool, len(parents))
	for _, p := range parents {
		v := r.localValue(p)
		if v == nil {
			continue
		}
		k := fmt.Sprint(v)
		if !seen[k] {
			seen[k] = true
			keys = append(keys, v)
		}
	}
	if len(keys) == 0 {
		for _, p := range parents {
			r.cache(p, []*T{})
		}
		return nil
	}

	children, err := Of[T](r.conn).WhereIn(r.fk, keys).Select()
	if err != nil {
		return err
	}

	buckets := make(map[string][]*T, len(keys))
	for _, c := range children {
		k := fmt.Sprint(fieldOf(c, r.fk))
		buckets[k] = append(buckets[k], c)
	}

	for _, p := range parents {
		list := buckets[fmt.Sprint(r.localValue(p))]
		if list == nil {
			list = []*T{}
		}
		r.cache(p, list)
	}
	return nil
}

// HasOne 声明一对一关联。
type HasOne[T any] struct{ relationCore }

// HasOneOf 创建一对一关联描述符。
func HasOneOf[T any](owner any, name, foreignKey, localKey string) *HasOne[T] {
	return &HasOne[T]{newCore(owner, name, KindHasOne, foreignKey, localKey)}
}

// Get 返回关联的单条记录；不存在时返回 (nil, nil)。
func (r *HasOne[T]) Get() (*T, error) {
	if b := baseOf(r.owner); b != nil {
		if v, ok := b.relation(r.name); ok {
			if one, ok := v.(*T); ok {
				return one, nil
			}
		}
	}

	v := r.localValue(r.owner)
	if v == nil {
		return nil, nil
	}

	one, err := Of[T](r.conn).Where(r.fk, v).Find()
	if err != nil {
		return nil, err
	}
	r.cache(r.owner, one)
	return one, nil
}

// preload 批量加载一对一关联。
func (r *HasOne[T]) preload(parents []any) error {
	var keys []any
	seen := make(map[string]bool, len(parents))
	for _, p := range parents {
		if v := r.localValue(p); v != nil {
			k := fmt.Sprint(v)
			if !seen[k] {
				seen[k] = true
				keys = append(keys, v)
			}
		}
	}
	if len(keys) == 0 {
		return nil
	}

	children, err := Of[T](r.conn).WhereIn(r.fk, keys).Select()
	if err != nil {
		return err
	}

	buckets := make(map[string]*T, len(keys))
	for _, c := range children {
		k := fmt.Sprint(fieldOf(c, r.fk))
		if _, exists := buckets[k]; !exists {
			buckets[k] = c
		}
	}

	for _, p := range parents {
		r.cache(p, buckets[fmt.Sprint(r.localValue(p))])
	}
	return nil
}

// BelongsTo 声明从属关联（子表持有外键）。
//
//	func (p *Post) User() *orm.BelongsTo[User] {
//	    return orm.BelongsToOf[User](p, "user", "user_id", "id")
//	}
type BelongsTo[T any] struct{ relationCore }

// BelongsToOf 创建从属关联描述符。
func BelongsToOf[T any](owner any, name, foreignKey, localKey string) *BelongsTo[T] {
	return &BelongsTo[T]{newCore(owner, name, KindBelongsTo, foreignKey, localKey)}
}

// Get 返回关联的父记录。
func (r *BelongsTo[T]) Get() (*T, error) {
	if b := baseOf(r.owner); b != nil {
		if v, ok := b.relation(r.name); ok {
			if one, ok := v.(*T); ok {
				return one, nil
			}
		}
	}

	v := r.localValue(r.owner)
	if v == nil {
		return nil, nil
	}

	one, err := Of[T](r.conn).Where(r.lk, v).Find()
	if err != nil {
		return nil, err
	}
	r.cache(r.owner, one)
	return one, nil
}

// preload 批量加载从属关联。
func (r *BelongsTo[T]) preload(parents []any) error {
	var keys []any
	seen := make(map[string]bool, len(parents))
	for _, p := range parents {
		if v := r.localValue(p); v != nil {
			k := fmt.Sprint(v)
			if !seen[k] {
				seen[k] = true
				keys = append(keys, v)
			}
		}
	}
	if len(keys) == 0 {
		return nil
	}

	related, err := Of[T](r.conn).WhereIn(r.lk, keys).Select()
	if err != nil {
		return err
	}

	buckets := make(map[string]*T, len(keys))
	for _, c := range related {
		buckets[fmt.Sprint(fieldOf(c, r.lk))] = c
	}

	for _, p := range parents {
		r.cache(p, buckets[fmt.Sprint(r.localValue(p))])
	}
	return nil
}

// ── 内部 ────────────────────────────────────────────────────────────

func newCore(owner any, name string, kind RelationKind, foreignKey, localKey string) relationCore {
	if localKey == "" {
		localKey = "id"
	}

	// 父对象取值的方向取决于关联类型
	parentKey := localKey
	if kind == KindBelongsTo {
		parentKey = foreignKey
	}

	return relationCore{
		name:      strings.ToLower(name),
		kind:      kind,
		owner:     owner,
		conn:      connOf(owner),
		fk:        foreignKey,
		lk:        localKey,
		parentKey: parentKey,
	}
}

// connOf 从模型实例上取连接（模型需嵌入 Base）。
func connOf(owner any) db.Conn {
	if h, ok := owner.(interface{ OrmConn() db.Conn }); ok {
		return h.OrmConn()
	}
	return nil
}

// baseOf 取模型实例内嵌的 Base。
func baseOf(owner any) *Base {
	if owner == nil {
		return nil
	}
	rv := reflect.ValueOf(owner)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return nil
	}
	rv = rv.Elem()
	if rv.Kind() != reflect.Struct {
		return nil
	}
	mt := metaOf(rv.Type())
	if mt.BaseIndex < 0 {
		return nil
	}
	b, _ := rv.Field(mt.BaseIndex).Addr().Interface().(*Base)
	return b
}

// fieldOf 按列名读取模型字段值。
func fieldOf(model any, column string) any {
	rv := reflect.ValueOf(model)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return nil
	}
	rv = rv.Elem()
	mt := metaOf(rv.Type())

	idx, ok := mt.ColIndex[column]
	if !ok {
		return nil
	}
	return rv.Field(mt.Fields[idx].Index).Interface()
}
