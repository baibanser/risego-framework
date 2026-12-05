// S1：验证 orm.Model[T] 的调用形态与 SQL 生成。
//
//	go run ./spikes/s1_orm
package main

import (
	"fmt"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/db/mock"
	"github.com/baibanser/risego-framework/orm"
)

// User 以一个嵌入字段获得 Save/Delete，其余全是普通结构体字段。
// 这就是「结构体即模型」的形态：没有基类继承、没有魔术方法。
type User struct {
	orm.Base
	ID   int64  `db:"id" pk:"true"`
	Name string `db:"name"`
	Age  int    `db:"age"`
}

func main() {
	conn := &mock.Conn{
		Columns:  []string{"id", "name", "age"},
		Data:     [][]any{{int64(1), "张三", int64(18)}},
		InsertID: 42,
		Affected: 1,
	}

	m := orm.Of[User](conn)

	fmt.Println("── 查询 ──────────────────────────────")
	u, err := m.Where("id", 1).Find()
	must(err)
	fmt.Printf("结果   : ID=%d Name=%s Age=%d\n", u.ID, u.Name, u.Age)
	fmt.Printf("SQL    : %s\n", conn.LastSQL())

	fmt.Println("\n── 修改后保存（自动 UPDATE）──────────")
	u.Name = "李四"
	must(u.Save())
	fmt.Printf("SQL    : %s\n", conn.LastSQL())

	fmt.Println("\n── 新建（自动 INSERT + 回填主键）─────")
	fresh := &User{Name: "王五", Age: 30}
	must(m.Create(fresh))
	fmt.Printf("回填ID : %d\n", fresh.ID)
	fmt.Printf("SQL    : %s\n", conn.LastSQL())

	fmt.Println("\n── 复杂查询 ──────────────────────────")
	sql, args := m.Where("status", 1).
		WhereGroup(func(g *db.Cond) { g.Where("level", ">", 3).WhereOr("vip", true) }).
		Order("id desc").Limit(10).ToSQL()
	fmt.Printf("SQL    : %s\n", sql)
	fmt.Printf("ARGS   : %v\n", args)
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
