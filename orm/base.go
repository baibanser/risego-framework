package orm

import (
	"errors"
	"reflect"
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
	exists bool
	origin map[string]any // 加载时的字段快照，用于脏检查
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
	now := time.Now()
	setTimeField(rv, mt.CreatedIndex, now)
	setTimeField(rv, mt.UpdatedIndex, now)

	data := extractData(rv, mt, false)
	if mt.PKIndex >= 0 && rv.Field(mt.PKIndex).IsZero() {
		delete(data, mt.PK)
	}

	id, err := tableOf(b).InsertGetID(data, mt.PK)
	if err != nil {
		return err
	}
	if mt.PKIndex >= 0 && rv.Field(mt.PKIndex).IsZero() {
		setField(rv.Field(mt.PKIndex), id)
	}

	b.exists = true
	b.origin = snapshot(rv, mt)
	return nil
}

func (b *Base) update(rv reflect.Value, mt *meta) error {
	if mt.PKIndex < 0 {
		return errNoPrimaryKey
	}

	data := changedData(rv, mt, b.origin)
	if len(data) == 0 {
		return nil // 没有变化，不产生 SQL（也不刷新 updated_at，与 TP 一致）
	}

	// 确实有变化，才刷新时间戳
	if mt.UpdatedIndex >= 0 {
		now := time.Now()
		setTimeField(rv, mt.UpdatedIndex, now)
		data[mt.UpdatedAt] = rv.Field(mt.UpdatedIndex).Interface()
	}

	_, err := tableOf(b).Where(mt.PK, rv.Field(mt.PKIndex).Interface()).Update(data)
	if err != nil {
		return err
	}

	b.origin = snapshot(rv, mt)
	return nil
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

	if mt.hasSoftDelete() {
		now := time.Now()
		if _, err := tableOf(b).Where(mt.PK, pkVal).
			Update(map[string]any{mt.SoftDelete: now}); err != nil {
			return err
		}
		if sd := mt.softField(rv); sd != nil {
			sd.DeletedAt = &now
		}
		return nil
	}

	if _, err := tableOf(b).Where(mt.PK, pkVal).Delete(); err != nil {
		return err
	}
	b.exists = false
	return nil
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

	pkVal := rv.Field(mt.PKIndex).Interface()
	if _, err := tableOf(b).Where(mt.PK, pkVal).
		Update(map[string]any{mt.SoftDelete: nil}); err != nil {
		return err
	}

	if sd := mt.softField(rv); sd != nil {
		sd.DeletedAt = nil
	}
	b.exists = true
	return nil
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
	return db.Table(b.conn, mt.Table)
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
func changedData(rv reflect.Value, mt *meta, origin map[string]any) map[string]any {
	data := make(map[string]any, 4)

	for _, f := range mt.Fields {
		// 主键与两个时间戳都不参与"业务字段变更"判断
		if f.PK || f.Column == mt.CreatedAt || f.Column == mt.UpdatedAt {
			continue
		}
		cur := rv.Field(f.Index).Interface()
		old, ok := origin[f.Column]
		if !ok || !equalValue(cur, old) {
			data[f.Column] = cur
		}
	}

	return data
}

func equalValue(a, b any) bool {
	if a == nil || b == nil {
		return a == b
	}
	return reflect.DeepEqual(a, b)
}

// snapshot 记录当前字段值，用于下次保存时做脏检查。
func snapshot(rv reflect.Value, mt *meta) map[string]any {
	out := make(map[string]any, len(mt.Fields))
	for _, f := range mt.Fields {
		out[f.Column] = rv.Field(f.Index).Interface()
	}
	return out
}
