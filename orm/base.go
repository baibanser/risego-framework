package orm

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/baibanser/risego-framework/db"
)

var (
	errNilModel     = errors.New("orm: model is nil")
	errNoPrimaryKey = errors.New("orm: primary key not found")
	errNotBound     = errors.New("orm: model is not bound to a connection (did you query it first?)")
)

// Base 是被模型嵌入的 ActiveRecord 基类，提供 Save / Delete 这类实例方法。
//
//	type User struct {
//	    orm.Base
//	    ID   int64  `db:"id" pk:"true"`
//	    Name string `db:"name"`
//	}
//
//	u, _ := orm.Of[User](conn).Where("id", 1).Find()
//	u.Name = "new"
//	u.Save()
//
// 设计说明：Base 必须知道「自己属于哪个结构体实例」，否则无法读写字段。
// 这个指针在查询/插入时由框架绑定（bindBase），所以模型必须以指针方式使用。
type Base struct {
	owner  any
	conn   db.Conn
	ctx    context.Context // 查询 ctx：加载/绑定时带入，Save/Delete 沿用（trace 面板依赖它识别请求）
	exists bool
	origin map[string]any // 加载时的字段快照，用于脏检查

	hidden   map[string]bool // 输出时隐藏的列
	visible  map[string]bool // 输出时只保留的列
	appended []string        // 输出时追加的虚拟字段

	relations map[string]any     // 预载/惰性加载的关联缓存
	counts    map[string]int64   // WithCount 的统计结果
	aggs      map[string]float64 // WithSum/WithMax/WithMin/WithAvg 的结果
}

// SoftDeletes 嵌入后即获得软删除能力。
//
//	type Post struct {
//	    orm.Base
//	    orm.SoftDeletes
//	    ID int64 `db:"id" pk:"true"`
//	}
//
// 默认列名 deleted_at；模型查询会自动追加 deleted_at IS NULL。
type SoftDeletes struct {
	DeletedAt *time.Time `db:"deleted_at"`
}

// Conn 暴露模型使用的连接，供关联描述符复用。
func (b *Base) Conn() db.Conn { return b.conn }

// Relation 返回已加载的关联数据（对应 ThinkPHP 的 $user->posts）。
//
//	posts, _ := u.Relation("posts")
func (b *Base) Relation(name string) (any, bool) {
	return b.relation(strings.ToLower(name))
}

func (b *Base) relation(name string) (any, bool) {
	v, ok := b.relations[name]
	return v, ok
}

func (b *Base) setRelation(name string, v any) {
	if b.relations == nil {
		b.relations = map[string]any{}
	}
	b.relations[name] = v
}

// setCount 记录关联统计结果。
func (b *Base) setCount(name string, n int64) {
	if b.counts == nil {
		b.counts = map[string]int64{}
	}
	b.counts[name] = n
}

// RelationCount 返回 WithCount 统计到的关联条数；未统计时为 0。
//
// 叫 RelationCount 而不是 Count：Model 上的 Count() 是「行数」，
// 两者同名会让 users[0].Count("posts") 看起来像「数一下用户」。
func (b *Base) RelationCount(name string) int64 {
	return b.counts[strings.ToLower(name)]
}

// setAgg 记录聚合结果（WithSum / WithMax / WithMin / WithAvg）。
func (b *Base) setAgg(key string, v float64) {
	if b.aggs == nil {
		b.aggs = map[string]float64{}
	}
	b.aggs[key] = v
}

// RelationAgg 返回任意聚合结果，键为 `{关联}_{函数}_{字段}`。
//
//	u.RelationAgg("orders_sum_amount")
func (b *Base) RelationAgg(key string) (float64, bool) {
	v, ok := b.aggs[strings.ToLower(key)]
	return v, ok
}

// RelationSum 返回 WithSum 的结果；未统计时为 0。
//
//	orm.Of[User](conn).WithSum("orders", "amount").Select()
//	u.RelationSum("orders", "amount")
func (b *Base) RelationSum(relation, column string) float64 {
	return b.aggs[aggKeyOf(relation, "sum", column)]
}

// RelationMax 返回 WithMax 的结果。
func (b *Base) RelationMax(relation, column string) float64 {
	return b.aggs[aggKeyOf(relation, "max", column)]
}

// RelationMin 返回 WithMin 的结果。
func (b *Base) RelationMin(relation, column string) float64 {
	return b.aggs[aggKeyOf(relation, "min", column)]
}

// RelationAvg 返回 WithAvg 的结果。
func (b *Base) RelationAvg(relation, column string) float64 {
	return b.aggs[aggKeyOf(relation, "avg", column)]
}

// aggKeyOf 拼聚合键，与 aggregate.key() 保持一致。
func aggKeyOf(relation, fn, column string) string {
	return strings.ToLower(relation) + "_" + strings.ToLower(fn) + "_" + strings.ToLower(column)
}

// Exists 报告这条记录是否已存在于数据库。
func (b *Base) Exists() bool { return b.exists }

// Save 依据 exists 自动判定 INSERT 或 UPDATE，与 ThinkPHP 的 $model->save() 一致。
//
// 已存在的记录只更新发生变化的字段（脏检查），无变化时不产生 SQL。
func (b *Base) Save() error {
	if b.owner == nil {
		return errNotBound
	}
	rv := reflect.ValueOf(b.owner).Elem()
	mt := metaOf(rv.Type())

	if !b.exists {
		return b.insert(rv, mt)
	}
	return b.update(rv, mt)
}

func (b *Base) insert(rv reflect.Value, mt *meta) error {
	if err := fireBeforeWrite(b.owner); err != nil {
		return err
	}
	if err := fireBeforeInsert(b.owner); err != nil {
		return err
	}

	now := time.Now()
	setTimeField(rv, mt.CreatedIndex, now)
	setTimeField(rv, mt.UpdatedIndex, now)

	data, err := extractData(rv, mt, false)
	if err != nil {
		return err
	}
	if mt.PKIndex >= 0 && rv.Field(mt.PKIndex).IsZero() {
		delete(data, mt.PK)
	}

	id, err := tableOf(b).InsertGetID(data, mt.PK)
	if err != nil {
		return err
	}
	if mt.PKIndex >= 0 && rv.Field(mt.PKIndex).IsZero() {
		_ = setField(rv.Field(mt.PKIndex), id)
	}

	b.exists = true
	b.origin = snapshot(rv, mt)

	if err := fireAfterInsert(b.owner); err != nil {
		return err
	}
	return fireAfterWrite(b.owner)
}

func (b *Base) update(rv reflect.Value, mt *meta) error {
	if mt.PKIndex < 0 {
		return errNoPrimaryKey
	}
	// 先算差异：真的没变化就什么也不做——不触发事件、不产生 SQL。
	// 这比 TP「先触发 before_write 再看有没有变化」更严格：
	// 一个叫 before_update 的事件，不应该在根本不更新时被调用。
	data, err := changedData(rv, mt, b.origin)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return nil
	}

	if err := fireBeforeWrite(b.owner); err != nil {
		return err
	}

	// before_write 可能改了字段，重新算一次差异
	data, err = changedData(rv, mt, b.origin)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return nil
	}

	if err := fireBeforeUpdate(b.owner); err != nil {
		return err
	}

	// 确实有变化，才刷新时间戳
	if mt.UpdatedIndex >= 0 {
		now := time.Now()
		setTimeField(rv, mt.UpdatedIndex, now)
		data[mt.UpdatedAt] = rv.Field(mt.UpdatedIndex).Interface()
	}

	_, err = tableOf(b).Where(mt.PK, rv.Field(mt.PKIndex).Interface()).Update(data)
	if err != nil {
		return err
	}

	b.origin = snapshot(rv, mt)

	if err := fireAfterUpdate(b.owner); err != nil {
		return err
	}
	return fireAfterWrite(b.owner)
}

// Delete 按主键删除。嵌入 SoftDeletes 时改为写入删除时间。
func (b *Base) Delete() error {
	if b.owner == nil {
		return errNotBound
	}
	rv := reflect.ValueOf(b.owner).Elem()
	mt := metaOf(rv.Type())
	if mt.PKIndex < 0 {
		return errNoPrimaryKey
	}

	pkVal := rv.Field(mt.PKIndex).Interface()

	if err := fireBeforeDelete(b.owner); err != nil {
		return err
	}

	if mt.hasSoftDelete() {
		now := time.Now()
		if _, err := tableOf(b).Where(mt.PK, pkVal).
			Update(map[string]any{mt.SoftDelete: now}); err != nil {
			return err
		}
		if sd := mt.softField(rv); sd != nil {
			sd.DeletedAt = &now
		}
		return fireAfterDelete(b.owner)
	}

	if _, err := tableOf(b).Where(mt.PK, pkVal).Delete(); err != nil {
		return err
	}
	b.exists = false
	return fireAfterDelete(b.owner)
}

// Restore 恢复被软删除的记录。模型未嵌入 SoftDeletes 时返回错误。
func (b *Base) Restore() error {
	if b.owner == nil {
		return errNotBound
	}
	rv := reflect.ValueOf(b.owner).Elem()
	mt := metaOf(rv.Type())
	if !mt.hasSoftDelete() {
		return errors.New("orm: model does not embed SoftDeletes")
	}
	if mt.PKIndex < 0 {
		return errNoPrimaryKey
	}

	if err := fireBeforeRestore(b.owner); err != nil {
		return err
	}

	pkVal := rv.Field(mt.PKIndex).Interface()
	if _, err := tableOf(b).Where(mt.PK, pkVal).
		Update(map[string]any{mt.SoftDelete: nil}); err != nil {
		return err
	}

	if sd := mt.softField(rv); sd != nil {
		sd.DeletedAt = nil
	}
	b.exists = true
	return fireAfterRestore(b.owner)
}

// Trashed 报告该记录是否已被软删除。
func (b *Base) Trashed() bool {
	if b.owner == nil {
		return false
	}
	rv := reflect.ValueOf(b.owner).Elem()
	mt := metaOf(rv.Type())
	if !mt.hasSoftDelete() {
		return false
	}
	sd := mt.softField(rv)
	return sd != nil && sd.DeletedAt != nil
}

// tableOf 返回当前模型对应的查询构造器。
func tableOf(b *Base) *db.Query {
	rv := reflect.ValueOf(b.owner).Elem()
	mt := metaOf(rv.Type())
	q := db.Table(b.conn, mt.Table)
	// 沿用模型绑定时携带的请求 ctx——SQL 观测（trace 面板）按 ctx
	// 找 Sink，用 Background 的查询不会出现在面板里。
	if b.ctx != nil {
		q = q.WithContext(b.ctx)
	}
	return q
}

// ── 内部辅助 ────────────────────────────────────────────────────────

func setTimeField(rv reflect.Value, index int, t time.Time) {
	if index < 0 {
		return
	}
	fv := rv.Field(index)
	switch fv.Type() {
	case timeType:
		fv.Set(reflect.ValueOf(t))
	case timePtrType:
		fv.Set(reflect.ValueOf(&t))
	}
}

// changedData 比较加载时的快照，只返回变化过的列。
func changedData(rv reflect.Value, mt *meta, origin map[string]any) (map[string]any, error) {
	data := make(map[string]any, 4)

	for _, f := range mt.Fields {
		// 主键与两个时间戳都不参与"业务字段变更"判断
		if f.PK || f.Column == mt.CreatedAt || f.Column == mt.UpdatedAt {
			continue
		}
		// 用「可写入数据库的形式」比较，而不是 Go 值本身。
		// 原因：map / slice 是引用类型，快照存引用等于没存——
		// 改了 map 内容，快照也跟着变，脏检查永远认为"没变化"。
		encoded, err := encodeField(f, rv)
		if err != nil {
			return nil, err
		}
		old, ok := origin[f.Column]
		if !ok || !equalValue(encoded, old) {
			data[f.Column] = encoded
		}
	}

	return data, nil
}

// encodeField 按 cast 规则把字段值转成可写库的形式。
func encodeField(f fieldMeta, rv reflect.Value) (any, error) {
	val := rv.Field(f.Index)
	if f.Cast == "" {
		return val.Interface(), nil
	}
	encoded, err := castEncode(f.Cast, val)
	if err != nil {
		return nil, fmt.Errorf("orm: encode %s: %w", f.Column, err)
	}
	return encoded, nil
}

func equalValue(a, b any) bool {
	if a == nil || b == nil {
		return a == b
	}
	return reflect.DeepEqual(a, b)
}

// snapshot 记录当前字段「可写库形式」的值，用于下次保存时做脏检查。
//
// 必须编码后再存：map/slice 是引用类型，直接存引用会让快照随字段一起变化，
// 脏检查就永远检测不到修改。
func snapshot(rv reflect.Value, mt *meta) map[string]any {
	out := make(map[string]any, len(mt.Fields))
	for _, f := range mt.Fields {
		encoded, err := encodeField(f, rv)
		if err != nil {
			encoded = rv.Field(f.Index).Interface()
		}
		out[f.Column] = encoded
	}
	return out
}
