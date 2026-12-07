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
	KindHasOne         RelationKind = "has_one"          // 父表主键 ← 子表外键，取一条
	KindHasMany        RelationKind = "has_many"         // 父表主键 ← 子表外键，取多条
	KindBelongsTo      RelationKind = "belongs_to"       // 父表外键 → 对端表主键
	KindBelongsToMany  RelationKind = "belongs_to_many"  // 经中间表，多对多
	KindHasManyThrough RelationKind = "has_many_through" // 经中间模型，远程一对多
	KindMorphOne       RelationKind = "morph_one"        // 多态：xxx_id + xxx_type，取一条
	KindMorphMany      RelationKind = "morph_many"       // 多态：xxx_id + xxx_type，取多条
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

	// 多对多：中间表
	pivotTable   string
	pivotLocal   string // 中间表指向父的列
	pivotForeign string // 中间表指向子的列

	// 通过关联：中间模型
	throughTable      string
	throughLocalKey   string // 中间表指向父的列
	throughForeignKey string // 子表指向中间表的列

	// 多态
	morphIDCol   string // 例如 commentable_id
	morphTypeCol string // 例如 commentable_type
	morphValue   string // 父模型的类型标识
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
	core := newCore(owner, name, KindHasMany, foreignKey, localKey)
	core.childTable = childTableOf[T]()
	return &HasMany[T]{core}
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

	children, err := preloadIn[T](r.conn, r.fk, keys)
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

// count 返回每个父对象的关联条数。
func (r *HasMany[T]) count(parents []any) (map[string]int64, error) {
	return countByForeign(r.conn, r.childTable, r.fk, parents, r.parentKey, childSoftField[T]())
}

// HasOne 声明一对一关联。
type HasOne[T any] struct{ relationCore }

// HasOneOf 创建一对一关联描述符。
func HasOneOf[T any](owner any, name, foreignKey, localKey string) *HasOne[T] {
	core := newCore(owner, name, KindHasOne, foreignKey, localKey)
	core.childTable = childTableOf[T]()
	return &HasOne[T]{core}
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

	children, err := preloadIn[T](r.conn, r.fk, keys)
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

// count 对一对一关联返回 0 或 1。
func (r *HasOne[T]) count(parents []any) (map[string]int64, error) {
	counts, err := countByForeign(r.conn, r.childTable, r.fk, parents, r.parentKey, childSoftField[T]())
	if err != nil {
		return nil, err
	}
	for k, v := range counts {
		if v > 1 {
			counts[k] = 1
		}
	}
	return counts, nil
}

// BelongsTo 声明从属关联（子表持有外键）。
//
//	func (p *Post) User() *orm.BelongsTo[User] {
//	    return orm.BelongsToOf[User](p, "user", "user_id", "id")
//	}
type BelongsTo[T any] struct{ relationCore }

// BelongsToOf 创建从属关联描述符。
func BelongsToOf[T any](owner any, name, foreignKey, localKey string) *BelongsTo[T] {
	core := newCore(owner, name, KindBelongsTo, foreignKey, localKey)
	core.childTable = childTableOf[T]()
	return &BelongsTo[T]{core}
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

	related, err := preloadIn[T](r.conn, r.lk, keys)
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

// count 从属关联对每个父对象最多 1 条。
//
// 必须回库验证关联行真实存在：悬空外键（指向已删除的记录）返回 0 而不是 1。
// 走 Of[T] 构造查询，与 preload 同一条软删除作用域——
// 「预载数据」与「条数统计」口径一致。
func (r *BelongsTo[T]) count(parents []any) (map[string]int64, error) {
	out := make(map[string]int64, len(parents))
	var keys []any
	for _, p := range parents {
		if v := r.localValue(p); v != nil {
			keys = append(keys, v)
		}
	}
	if len(keys) == 0 {
		return out, nil
	}

	exist := map[string]bool{}
	for start := 0; start < len(keys); start += inChunkSize {
		end := min(start+inChunkSize, len(keys))
		children, err := Of[T](r.conn).WhereIn(r.lk, keys[start:end]).Select()
		if err != nil {
			return nil, err
		}
		for _, c := range children {
			exist[fmt.Sprint(fieldOf(c, r.lk))] = true
		}
	}
	for _, p := range parents {
		if v := r.localValue(p); v != nil {
			if exist[fmt.Sprint(v)] {
				out[fmt.Sprint(v)] = 1
			}
		}
	}
	return out, nil
}

// ── 内部 ────────────────────────────────────────────────────────────

// childTableOf 推断关联目标的表名。
func childTableOf[T any]() string {
	var zero T
	return metaOf(reflect.TypeOf(zero)).Table
}

// childSoftField 返回子模型的软删除字段（没有则空串）。
// 供计数查询对齐 preload 的软删除口径。
func childSoftField[T any]() string {
	var zero T
	mt := metaOf(reflect.TypeOf(zero))
	if mt.hasSoftDelete() {
		return mt.SoftDelete
	}
	return ""
}

// inChunkSize 是预载 IN 键集的单批上限：PG 单语句绑定参数 65535，
// 父对象极多时一次 IN 全量会触顶（bind message has N parameters）。
const inChunkSize = 65535

// preloadIn 分块执行 IN 预载并合并结果。
// 键集不超过单批上限时与直接 WhereIn 等价。
func preloadIn[T any](conn db.Conn, field string, keys []any) ([]*T, error) {
	if len(keys) <= inChunkSize {
		return Of[T](conn).WhereIn(field, keys).Select()
	}
	var out []*T
	for start := 0; start < len(keys); start += inChunkSize {
		end := min(start+inChunkSize, len(keys))
		rows, err := Of[T](conn).WhereIn(field, keys[start:end]).Select()
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	return out, nil
}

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
	if h, ok := owner.(interface{ Conn() db.Conn }); ok {
		return h.Conn()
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

// counter 是关联描述符的内部协议：批量统计条数并写回父对象。
type counter interface {
	countInto(parents []any, name string) error
}

// attachCounts 把「父键 → 条数」写回每个父对象。
func attachCounts(parents []any, parentKey, name string, counts map[string]int64) {
	for _, p := range parents {
		k := fmt.Sprint(fieldOf(p, parentKey))
		if b := baseOf(p); b != nil {
			b.setCount(name, counts[k])
		}
	}
}

// countInto 统计一对多关联。
func (r *HasMany[T]) countInto(parents []any, name string) error {
	counts, err := r.count(parents)
	if err != nil {
		return err
	}
	attachCounts(parents, r.parentKey, name, counts)
	return nil
}

// countInto 统计一对一关联。
func (r *HasOne[T]) countInto(parents []any, name string) error {
	counts, err := r.count(parents)
	if err != nil {
		return err
	}
	attachCounts(parents, r.parentKey, name, counts)
	return nil
}

// countInto 统计从属关联。
func (r *BelongsTo[T]) countInto(parents []any, name string) error {
	counts, err := r.count(parents)
	if err != nil {
		return err
	}
	attachCounts(parents, r.parentKey, name, counts)
	return nil
}

// countByForeign 按外键分组统计：一次 SQL 拿到所有父对象的条数。
func countByForeign(conn db.Conn, table, fk string, parents []any, parentKey, softField string) (map[string]int64, error) {
	keys, err := parentKeys(parents, parentKey)
	if err != nil || len(keys) == 0 {
		return map[string]int64{}, err
	}

	// 软删除感知：与 preload（经 Of 自动加 WhereNull）同一口径，
	// 否则「列表页显示 5 条、详情页只有 3 条」。
	// 键集按绑定参数上限分块，跨块计数求和。
	out := make(map[string]int64, len(keys))
	for start := 0; start < len(keys); start += inChunkSize {
		end := min(start+inChunkSize, len(keys))
		q := db.Table(conn, table).
			Field(fk).
			Field(`COUNT(*) AS "__cnt"`).
			WhereIn(fk, keys[start:end])
		if softField != "" {
			q = q.WhereNull(softField)
		}
		rows, err := q.Group(fk).Select()
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if n, ok := toInt64OK(row["__cnt"]); ok {
				out[fmt.Sprint(row[fk])] += n
			}
		}
	}
	return out, nil
}

// toInt64OK 把计数结果转成 int64。
func toInt64OK(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case int:
		return int64(x), true
	case int32:
		return int64(x), true
	case float64:
		return int64(x), true
	case []byte:
		var n int64
		for _, b := range x {
			if b < '0' || b > '9' {
				return 0, false
			}
			n = n*10 + int64(b-'0')
		}
		return n, true
	}
	return 0, false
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
