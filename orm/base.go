package orm

import (
	"errors"
	"reflect"

	"github.com/baibanser/risego-framework/db"
)

var (
	errNilModel     = errors.New("orm: model is nil")
	errNoPrimaryKey = errors.New("orm: primary key not found")
	errNotBound     = errors.New("orm: model is not bound to a connection (did you forget to query it first?)")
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
}

// tableOf 返回当前模型对应的查询构造器。
func tableOf(b *Base) *db.Query {
	rv := reflect.ValueOf(b.owner).Elem()
	mt := metaOf(rv.Type())
	return db.Table(b.conn, mt.Table)
}

// Exists 报告这条记录是否已存在于数据库。
func (b *Base) Exists() bool { return b.exists }

// Save 依据 exists 自动判定 INSERT 或 UPDATE，与 ThinkPHP 的 $model->save() 一致。
func (b *Base) Save() error {
	if b.owner == nil {
		return errNotBound
	}
	rv := reflect.ValueOf(b.owner).Elem()
	mt := metaOf(rv.Type())

	if !b.exists {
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
		return nil
	}

	if mt.PKIndex < 0 {
		return errNoPrimaryKey
	}
	data := extractData(rv, mt, true)
	_, err := tableOf(b).Where(mt.PK, rv.Field(mt.PKIndex).Interface()).Update(data)
	return err
}

// Delete 按主键删除，并把自身标记为已删除。
func (b *Base) Delete() error {
	if b.owner == nil {
		return errNotBound
	}
	rv := reflect.ValueOf(b.owner).Elem()
	mt := metaOf(rv.Type())
	if mt.PKIndex < 0 {
		return errNoPrimaryKey
	}
	if _, err := tableOf(b).Where(mt.PK, rv.Field(mt.PKIndex).Interface()).Delete(); err != nil {
		return err
	}
	b.exists = false
	return nil
}
