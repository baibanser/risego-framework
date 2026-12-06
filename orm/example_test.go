package orm_test

import (
	"fmt"
	"time"

	"github.com/baibanser/risego-framework/db/mock"
	"github.com/baibanser/risego-framework/orm"
)

type Memo struct {
	orm.Base
	orm.SoftDeletes // 嵌入后查询自动带 deleted_at IS NULL

	ID        int64     `db:"id" pk:"true"`
	Title     string    `db:"title"`
	Status    int       `db:"status"`
	CreatedAt time.Time `db:"created_at"`
}

// 获取器：只在 Attr() / ToMap() 时生效，直读 a.Status 不触发。
func (m *Memo) GetStatusTextAttr(any) any {
	if m.Status == 1 {
		return "已发布"
	}
	return "草稿"
}

// 查询与读取。这里的 conn 换成 ctx.DB() 得到的就是真实数据库。
func ExampleOf() {
	conn := &mock.Conn{
		Columns: []string{"id", "title", "status", "created_at", "deleted_at"},
		Data: [][]any{
			{int64(1), "上手 RiseGo", int64(1), time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC), nil},
		},
	}

	a, err := orm.Of[Memo](conn).Where("id", 1).Find()
	if err != nil {
		panic(err)
	}

	fmt.Println(a.Title)
	fmt.Println(a.Attr("status_text"))
	fmt.Println(conn.LastSQL())

	// Output:
	// 上手 RiseGo
	// 已发布
	// SELECT * FROM "memo" WHERE "deleted_at" IS NULL AND "id" = $1 LIMIT 1
}

// Find 未命中返回 (nil, nil)，与 ThinkPHP 的 find() 返回 null 一致。
func ExampleOf_miss() {
	conn := &mock.Conn{Columns: []string{"id"}, Data: nil}

	a, err := orm.Of[Memo](conn).Where("id", 999).Find()
	fmt.Println(a == nil, err)

	// Output:
	// true <nil>
}

// ToMap 把模型转成 map，套用获取器并遵循 hidden 配置。
func ExampleBase_ToMap() {
	conn := &mock.Conn{
		Columns: []string{"id", "title", "status", "created_at", "deleted_at"},
		Data: [][]any{
			{int64(2), "草稿箱", int64(0), time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC), nil},
		},
	}

	a, _ := orm.Of[Memo](conn).Find()
	a.Hidden("deleted_at", "created_at")

	for _, k := range []string{"id", "title", "status_text"} {
		fmt.Printf("%s=%v\n", k, a.ToMap()[k])
	}
	if _, ok := a.ToMap()["deleted_at"]; ok {
		fmt.Println("deleted_at 未被隐藏")
	}

	// Output:
	// id=2
	// title=草稿箱
	// status_text=草稿
}
