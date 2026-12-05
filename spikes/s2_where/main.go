// S2：验证 Where 的多形态变参能否覆盖 ThinkPHP 的日常写法。
//
//	go run ./spikes/s2_where
package main

import (
	"fmt"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/db/mock"
)

func main() {
	fmt.Println("── 合法写法 ──────────────────────────────────────────────")

	cases := []struct {
		desc string
		call func(*db.Query) *db.Query
	}{
		{"Where(\"id\", 1)", func(q *db.Query) *db.Query { return q.Where("id", 1) }},
		{"Where(\"age\", \">\", 18)", func(q *db.Query) *db.Query { return q.Where("age", ">", 18) }},
		{"Where(\"id\", []int{1,2})", func(q *db.Query) *db.Query { return q.Where("id", []int{1, 2}) }},
		{"Where(map{a:1,b:2})", func(q *db.Query) *db.Query { return q.Where(map[string]any{"a": 1, "b": 2}) }},
		{"WhereIn(\"id\", [1,2])", func(q *db.Query) *db.Query { return q.WhereIn("id", []int{1, 2}) }},
		{"WhereBetween(\"t\", a, b)", func(q *db.Query) *db.Query { return q.WhereBetween("t", "a", "b") }},
		{"WhereNull(\"deleted_at\")", func(q *db.Query) *db.Query { return q.WhereNull("deleted_at") }},
		{"Where(\"name\", \"like\", \"%张%\")", func(q *db.Query) *db.Query { return q.Where("name", "like", "%张%") }},
		{"WhereGroup(a=1 OR b=2)", func(q *db.Query) *db.Query {
			return q.WhereGroup(func(g *db.Cond) { g.Where("a", 1).WhereOr("b", 2) })
		}},
		{"Where(\"a\",1).WhereOr(\"b\",2)", func(q *db.Query) *db.Query { return q.Where("a", 1).WhereOr("b", 2) }},
	}

	for _, c := range cases {
		sql, args := c.call(db.Table(&mock.Conn{}, "user")).ToSQL()
		fmt.Printf("%-34s → %s  %v\n", c.desc, sql, args)
	}

	fmt.Println("\n── 非法写法（必须报错，不能静默生成错 SQL）───────────────")
	bad := []struct {
		desc string
		call func(*db.Query) *db.Query
	}{
		{"Where(\"id\") 缺值", func(q *db.Query) *db.Query { return q.Where("id") }},
		{"Where(\"id\", \"hack\", 1) 非法运算符", func(q *db.Query) *db.Query { return q.Where("id", "hack", 1) }},
		{"Where(\"id\", \"in\", 1) 非切片", func(q *db.Query) *db.Query { return q.Where("id", "in", 1) }},
	}

	for _, c := range bad {
		q := c.call(db.Table(&mock.Conn{}, "user"))
		fmt.Printf("%-34s → err=%v\n", c.desc, q.Err())
	}

	fmt.Println("\n── 写时复制：链式调用不污染上游 ──────────────────────────")
	base := db.Table(&mock.Conn{}, "user")
	_ = base.Where("id", 1)
	sql, _ := base.ToSQL()
	fmt.Printf("base 的 SQL 仍是: %s\n", sql)
}
