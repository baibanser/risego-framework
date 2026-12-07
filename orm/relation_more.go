package orm

import (
	"fmt"
	"reflect"

	"github.com/baibanser/risego-framework/db"
)

// ── 多对多 ──────────────────────────────────────────────────────────

// BelongsToMany 声明多对多关联（中间表）。
//
//	func (u *User) Roles() *orm.BelongsToMany[Role] {
//	    return orm.BelongsToManyOf[Role](u, "roles",
//	        "user_role",  // 中间表
//	        "user_id",    // 中间表指向本表
//	        "role_id",    // 中间表指向对端表
//	    )
//	}
type BelongsToMany[T any] struct{ relationCore }

// BelongsToManyOf 创建多对多关联描述符。
func BelongsToManyOf[T any](owner any, name, pivotTable, pivotLocal, pivotForeign string) *BelongsToMany[T] {
	core := newCore(owner, name, KindBelongsToMany, "id", "id")
	core.childTable = childTableOf[T]()
	core.pivotTable = pivotTable
	core.pivotLocal = pivotLocal
	core.pivotForeign = pivotForeign
	return &BelongsToMany[T]{relationCore: core}
}

// Get 返回关联记录。
func (r *BelongsToMany[T]) Get() ([]*T, error) {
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

	buckets, err := r.load([]any{v})
	if err != nil {
		return nil, err
	}
	list := buckets[fmt.Sprint(v)]
	if list == nil {
		list = []*T{}
	}
	r.cache(r.owner, list)
	return list, nil
}

// load 用三次查询完成：中间表 → 对端表 → 分桶。
func (r *BelongsToMany[T]) load(parentKeys []any) (map[string][]*T, error) {
	// 1. 中间表：取 (父, 子) 对。键集分块，防 PG 绑定参数触顶。
	var rows []map[string]any
	for start := 0; start < len(parentKeys); start += inChunkSize {
		end := min(start+inChunkSize, len(parentKeys))
		part, err := db.Table(r.conn, r.pivotTable).
			Field(r.pivotLocal, r.pivotForeign).
			WhereIn(r.pivotLocal, parentKeys[start:end]).
			Select()
		if err != nil {
			return nil, err
		}
		rows = append(rows, part...)
	}

	childIDs := make([]any, 0, len(rows))
	// 子 ID → 父键列表
	owners := make(map[string][]string, len(rows))
	seen := map[string]bool{}

	for _, row := range rows {
		pk := fmt.Sprint(row[r.pivotLocal])
		ck := fmt.Sprint(row[r.pivotForeign])

		owners[ck] = append(owners[ck], pk)
		if !seen[ck] {
			seen[ck] = true
			childIDs = append(childIDs, row[r.pivotForeign])
		}
	}

	if len(childIDs) == 0 {
		return map[string][]*T{}, nil
	}

	// 2. 对端表
	children, err := preloadIn[T](r.conn, "id", childIDs)
	if err != nil {
		return nil, err
	}

	byID := make(map[string]*T, len(children))
	for _, c := range children {
		byID[fmt.Sprint(fieldOf(c, "id"))] = c
	}

	// 3. 按父键分桶
	out := make(map[string][]*T, len(owners))
	for ck, pks := range owners {
		child, ok := byID[ck]
		if !ok {
			continue
		}
		for _, pk := range pks {
			out[pk] = append(out[pk], child)
		}
	}
	return out, nil
}

// preload 批量加载多对多关联。
func (r *BelongsToMany[T]) preload(parents []any) error {
	var keys []any
	seen := map[string]bool{}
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

	buckets, err := r.load(keys)
	if err != nil {
		return err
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
func (r *BelongsToMany[T]) count(parents []any) (map[string]int64, error) {
	keys, err := parentKeys(parents, r.parentKey)
	if err != nil || len(keys) == 0 {
		return nil, err
	}

	out := make(map[string]int64, len(keys))
	for start := 0; start < len(keys); start += inChunkSize {
		end := min(start+inChunkSize, len(keys))
		rows, err := db.Table(r.conn, r.pivotTable).
			Field(r.pivotLocal).
			Field(`COUNT(*) AS "__cnt"`).
			WhereIn(r.pivotLocal, keys[start:end]).
			Group(r.pivotLocal).
			Select()
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if n, ok := toInt64OK(row["__cnt"]); ok {
				out[fmt.Sprint(row[r.pivotLocal])] += n
			}
		}
	}
	return out, nil
}

// ── 通过关联 ────────────────────────────────────────────────────────

// HasManyThrough 声明「通过中间模型」的一对多关联。
//
//	// User → Post → Comment
//	func (u *User) Comments() *orm.HasManyThrough[Comment] {
//	    return orm.HasManyThroughOf[Comment](u, "comments",
//	        "post",     // 中间表
//	        "user_id",  // post.user_id = user.id
//	        "post_id",  // comment.post_id = post.id
//	    )
//	}
type HasManyThrough[T any] struct{ relationCore }

// HasManyThroughOf 创建通过关联描述符。
func HasManyThroughOf[T any](owner any, name, throughTable, throughLocalKey, foreignKey string) *HasManyThrough[T] {
	core := newCore(owner, name, KindHasManyThrough, foreignKey, "id")
	core.childTable = childTableOf[T]()
	core.throughTable = throughTable
	core.throughLocalKey = throughLocalKey
	core.throughForeignKey = foreignKey
	return &HasManyThrough[T]{relationCore: core}
}

// Get 返回通过中间模型关联到的记录。
func (r *HasManyThrough[T]) Get() ([]*T, error) {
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

	buckets, err := r.load([]any{v})
	if err != nil {
		return nil, err
	}
	list := buckets[fmt.Sprint(v)]
	if list == nil {
		list = []*T{}
	}
	r.cache(r.owner, list)
	return list, nil
}

// load 两段查询：中间表 → 目标表 → 按父键分桶。
func (r *HasManyThrough[T]) load(parentKeys []any) (map[string][]*T, error) {
	// 1. 中间表：取 (parentKey, throughID)
	rows, err := db.Table(r.conn, r.throughTable).
		Field(r.throughLocalKey).
		Field("id").
		WhereIn(r.throughLocalKey, parentKeys).
		Select()
	if err != nil {
		return nil, err
	}

	throughIDs := make([]any, 0, len(rows))
	// throughID → 父键
	owners := make(map[string]string, len(rows))
	seen := map[string]bool{}

	for _, row := range rows {
		pk := fmt.Sprint(row[r.throughLocalKey])
		tid := fmt.Sprint(row["id"])
		owners[tid] = pk

		if !seen[tid] {
			seen[tid] = true
			throughIDs = append(throughIDs, row["id"])
		}
	}

	if len(throughIDs) == 0 {
		return map[string][]*T{}, nil
	}

	// 2. 目标表
	children, err := Of[T](r.conn).WhereIn(r.fk, throughIDs).Select()
	if err != nil {
		return nil, err
	}

	out := make(map[string][]*T, len(parentKeys))
	for _, c := range children {
		tid := fmt.Sprint(fieldOf(c, r.fk))
		pk, ok := owners[tid]
		if !ok {
			continue
		}
		out[pk] = append(out[pk], c)
	}
	return out, nil
}

// preload 批量加载通过关联。
func (r *HasManyThrough[T]) preload(parents []any) error {
	keys, err := parentKeys(parents, r.parentKey)
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		return nil
	}

	buckets, err := r.load(keys)
	if err != nil {
		return err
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
func (r *HasManyThrough[T]) count(parents []any) (map[string]int64, error) {
	keys, err := parentKeys(parents, r.parentKey)
	if err != nil || len(keys) == 0 {
		return nil, err
	}

	buckets, err := r.load(keys)
	if err != nil {
		return nil, err
	}

	out := make(map[string]int64, len(buckets))
	for k, v := range buckets {
		out[k] = int64(len(v))
	}
	return out, nil
}

// ── 多态 ────────────────────────────────────────────────────────────

// MorphMany 声明多态一对多（对应 TP 的 morphMany）。
//
//	// post / video 都通过 commentable 关联评论
//	func (p *Post) Comments() *orm.MorphMany[Comment] {
//	    return orm.MorphManyOf[Comment](p, "comments", "commentable")
//	}
//
// 子表需要有 commentable_id 与 commentable_type 两列。
type MorphMany[T any] struct{ relationCore }

// MorphManyOf 创建多态一对多关联描述符。
func MorphManyOf[T any](owner any, name, morphName string) *MorphMany[T] {
	core := newCore(owner, name, KindMorphMany, morphName+"_id", "id")
	core.childTable = childTableOf[T]()
	core.morphIDCol = morphName + "_id"
	core.morphTypeCol = morphName + "_type"
	core.morphValue = morphValueOf(owner)
	return &MorphMany[T]{relationCore: core}
}

// Get 返回关联记录。
func (r *MorphMany[T]) Get() ([]*T, error) {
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

	buckets, err := r.load([]any{v})
	if err != nil {
		return nil, err
	}
	list := buckets[fmt.Sprint(v)]
	if list == nil {
		list = []*T{}
	}
	r.cache(r.owner, list)
	return list, nil
}

// load 一次查询：按 (id, type) 过滤后分桶。
func (r *MorphMany[T]) load(parentKeys []any) (map[string][]*T, error) {
	children, err := Of[T](r.conn).
		WhereIn(r.morphIDCol, parentKeys).
		Where(r.morphTypeCol, r.morphValue).
		Select()
	if err != nil {
		return nil, err
	}

	out := make(map[string][]*T, len(parentKeys))
	for _, c := range children {
		key := fmt.Sprint(fieldOf(c, r.morphIDCol))
		out[key] = append(out[key], c)
	}
	return out, nil
}

// preload 批量加载多态关联。
func (r *MorphMany[T]) preload(parents []any) error {
	keys, err := parentKeys(parents, r.parentKey)
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		return nil
	}

	buckets, err := r.load(keys)
	if err != nil {
		return err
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
func (r *MorphMany[T]) count(parents []any) (map[string]int64, error) {
	keys, err := parentKeys(parents, r.parentKey)
	if err != nil || len(keys) == 0 {
		return nil, err
	}

	buckets, err := r.load(keys)
	if err != nil {
		return nil, err
	}

	out := make(map[string]int64, len(buckets))
	for k, v := range buckets {
		out[k] = int64(len(v))
	}
	return out, nil
}

// MorphOne 声明多态一对一。
type MorphOne[T any] struct{ relationCore }

// MorphOneOf 创建多态一对一关联描述符。
func MorphOneOf[T any](owner any, name, morphName string) *MorphOne[T] {
	core := newCore(owner, name, KindMorphOne, morphName+"_id", "id")
	core.childTable = childTableOf[T]()
	core.morphIDCol = morphName + "_id"
	core.morphTypeCol = morphName + "_type"
	core.morphValue = morphValueOf(owner)
	return &MorphOne[T]{relationCore: core}
}

// Get 返回关联的单条记录。
func (r *MorphOne[T]) Get() (*T, error) {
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

	one, err := Of[T](r.conn).
		Where(r.morphIDCol, v).
		Where(r.morphTypeCol, r.morphValue).
		Find()
	if err != nil {
		return nil, err
	}
	r.cache(r.owner, one)
	return one, nil
}

// preload 批量加载多态一对一。
func (r *MorphOne[T]) preload(parents []any) error {
	keys, err := parentKeys(parents, r.parentKey)
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		return nil
	}

	children, err := Of[T](r.conn).
		WhereIn(r.morphIDCol, keys).
		Where(r.morphTypeCol, r.morphValue).
		Select()
	if err != nil {
		return err
	}

	buckets := make(map[string]*T, len(keys))
	for _, c := range children {
		k := fmt.Sprint(fieldOf(c, r.morphIDCol))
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
func (r *MorphOne[T]) count(parents []any) (map[string]int64, error) {
	keys, err := parentKeys(parents, r.parentKey)
	if err != nil || len(keys) == 0 {
		return nil, err
	}

	children, err := Of[T](r.conn).
		WhereIn(r.morphIDCol, keys).
		Where(r.morphTypeCol, r.morphValue).
		Select()
	if err != nil {
		return nil, err
	}

	out := make(map[string]int64, len(keys))
	for _, c := range children {
		out[fmt.Sprint(fieldOf(c, r.morphIDCol))] = 1
	}
	return out, nil
}

// ── 内部辅助 ────────────────────────────────────────────────────────

// morphValueOf 取父模型的类型标识（表名）。
func morphValueOf(owner any) string {
	rv := reflect.ValueOf(owner)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return ""
	}
	return metaOf(rv.Elem().Type()).Table
}

// parentKeys 收集父对象的关联键并去重。
func parentKeys(parents []any, key string) ([]any, error) {
	keys := make([]any, 0, len(parents))
	seen := make(map[string]bool, len(parents))

	for _, p := range parents {
		v := fieldOf(p, key)
		if v == nil {
			continue
		}
		k := fmt.Sprint(v)
		if !seen[k] {
			seen[k] = true
			keys = append(keys, v)
		}
	}
	return keys, nil
}

// ── 计数写回 ────────────────────────────────────────────────────────

// countInto 统计多对多关联。
func (r *BelongsToMany[T]) countInto(parents []any, name string) error {
	counts, err := r.count(parents)
	if err != nil {
		return err
	}
	attachCounts(parents, r.parentKey, name, counts)
	return nil
}

// countInto 统计通过关联。
func (r *HasManyThrough[T]) countInto(parents []any, name string) error {
	counts, err := r.count(parents)
	if err != nil {
		return err
	}
	attachCounts(parents, r.parentKey, name, counts)
	return nil
}

// countInto 统计多态一对多。
func (r *MorphMany[T]) countInto(parents []any, name string) error {
	counts, err := r.count(parents)
	if err != nil {
		return err
	}
	attachCounts(parents, r.parentKey, name, counts)
	return nil
}

// countInto 统计多态一对一。
func (r *MorphOne[T]) countInto(parents []any, name string) error {
	counts, err := r.count(parents)
	if err != nil {
		return err
	}
	attachCounts(parents, r.parentKey, name, counts)
	return nil
}
