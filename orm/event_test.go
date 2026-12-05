package orm_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/baibanser/risego-framework/db/mock"
	"github.com/baibanser/risego-framework/orm"
)

// EventUser 记录事件触发顺序。trace 是未导出字段，元数据会跳过。
type EventUser struct {
	orm.Base
	ID    int64  `db:"id" pk:"true"`
	Name  string `db:"name"`
	trace *[]string
}

func (u *EventUser) record(name string) { *u.trace = append(*u.trace, name) }

func (u *EventUser) BeforeWrite() error  { u.record("before_write"); return nil }
func (u *EventUser) BeforeInsert() error { u.record("before_insert"); return nil }
func (u *EventUser) AfterInsert() error  { u.record("after_insert"); return nil }
func (u *EventUser) BeforeUpdate() error { u.record("before_update"); return nil }
func (u *EventUser) AfterUpdate() error  { u.record("after_update"); return nil }
func (u *EventUser) AfterWrite() error   { u.record("after_write"); return nil }
func (u *EventUser) BeforeDelete() error { u.record("before_delete"); return nil }
func (u *EventUser) AfterDelete() error  { u.record("after_delete"); return nil }

func TestEventsOnInsert(t *testing.T) {
	var trace []string
	u := &EventUser{Name: "a", trace: &trace}

	if err := orm.Of[EventUser](&mock.Conn{InsertID: 1}).Create(u); err != nil {
		t.Fatal(err)
	}

	want := []string{"before_write", "before_insert", "after_insert", "after_write"}
	if !reflect.DeepEqual(trace, want) {
		t.Fatalf("事件顺序不符\nwant %v\n got %v", want, trace)
	}
}

func TestEventsOnUpdate(t *testing.T) {
	conn := &mock.Conn{
		Columns: []string{"id", "name"},
		Data:    [][]any{{int64(1), "old"}},
	}

	u, err := orm.Of[EventUser](conn).Where("id", 1).Find()
	if err != nil {
		t.Fatal(err)
	}

	var trace []string
	u.trace = &trace
	u.Name = "new"

	if err := u.Save(); err != nil {
		t.Fatal(err)
	}

	want := []string{"before_write", "before_update", "after_update", "after_write"}
	if !reflect.DeepEqual(trace, want) {
		t.Fatalf("事件顺序不符\nwant %v\n got %v", want, trace)
	}
}

// 没有变化时不应触发 update 事件，也不产生 SQL。
func TestEventsSkippedWhenNoChange(t *testing.T) {
	conn := &mock.Conn{
		Columns: []string{"id", "name"},
		Data:    [][]any{{int64(1), "same"}},
	}

	u, _ := orm.Of[EventUser](conn).Where("id", 1).Find()
	var trace []string
	u.trace = &trace

	conn.Reset()
	if err := u.Save(); err != nil {
		t.Fatal(err)
	}

	if len(trace) != 0 {
		t.Fatalf("无变更不应触发事件: %v", trace)
	}
	if len(conn.Queries) != 0 {
		t.Fatalf("无变更不应产生 SQL: %v", conn.Queries)
	}
}

func TestEventsOnDelete(t *testing.T) {
	conn := &mock.Conn{
		Columns:  []string{"id", "name"},
		Data:     [][]any{{int64(1), "x"}},
		Affected: 1,
	}

	u, _ := orm.Of[EventUser](conn).Where("id", 1).Find()
	var trace []string
	u.trace = &trace

	if err := u.Delete(); err != nil {
		t.Fatal(err)
	}

	want := []string{"before_delete", "after_delete"}
	if !reflect.DeepEqual(trace, want) {
		t.Fatalf("事件顺序不符\nwant %v\n got %v", want, trace)
	}
}

// 事件返回错误必须中断操作。
type GuardedUser struct {
	orm.Base
	ID   int64  `db:"id" pk:"true"`
	Name string `db:"name"`
}

var errGuard = errors.New("blocked")

func (u *GuardedUser) BeforeInsert() error { return errGuard }

func TestEventAbortsOperation(t *testing.T) {
	conn := &mock.Conn{InsertID: 1}
	err := orm.Of[GuardedUser](conn).Create(&GuardedUser{Name: "x"})
	if !errors.Is(err, errGuard) {
		t.Fatalf("应返回事件错误，实际 %v", err)
	}
	if len(conn.Queries) != 0 {
		t.Fatalf("事件返回错误后不应执行 SQL: %v", conn.Queries)
	}
}

// before_write 修改字段应被写入（事件在取数据之前触发）。
type NormalizeUser struct {
	orm.Base
	ID   int64  `db:"id" pk:"true"`
	Name string `db:"name"`
}

func (u *NormalizeUser) BeforeWrite() error {
	u.Name = "normalized:" + u.Name
	return nil
}

func TestBeforeWriteCanMutateFields(t *testing.T) {
	conn := &mock.Conn{InsertID: 1}
	u := &NormalizeUser{Name: "abc"}

	if err := orm.Of[NormalizeUser](conn).Create(u); err != nil {
		t.Fatal(err)
	}
	if u.Name != "normalized:abc" {
		t.Fatalf("before_write 的改动未生效: %q", u.Name)
	}
	if args := conn.LastArgs(); len(args) == 0 || args[0] != "normalized:abc" {
		t.Fatalf("写入值未包含改动: %#v", args)
	}
}
