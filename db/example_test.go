package db_test

import (
	"fmt"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/db/mock"
)

// 构造器只描述结构，具体的标识符引用与占位符由方言决定。
// 这里的 conn 换成 db/pgx 的连接，产出的 SQL 完全一样。
func ExampleTable() {
	conn := &mock.Conn{}

	sql, args := db.Table(conn, "user").
		Field("id", "name").
		Where("status", 1).
		WhereIn("role", []any{"admin", "editor"}).
		Order("id desc").
		Limit(10).
		ToSQL()

	fmt.Println(sql)
	fmt.Println(args)

	// Output:
	// SELECT "id", "name" FROM "user" WHERE "status" = $1 AND "role" IN ($2, $3) ORDER BY "id" DESC LIMIT 10
	// [1 admin editor]
}

// 嵌套条件：WhereGroup 生成一对括号，组内用 OR。
func ExampleQuery_WhereGroup() {
	conn := &mock.Conn{}

	sql, args := db.Table(conn, "post").
		Where("status", 1).
		WhereGroup(func(c *db.Cond) {
			c.Where("title", "like", "%go%").
				WhereOr("body", "like", "%go%")
		}).
		ToSQL()

	fmt.Println(sql)
	fmt.Println(args)

	// Output:
	// SELECT * FROM "post" WHERE "status" = $1 AND ("title" LIKE $2 OR "body" LIKE $3)
	// [1 %go% %go%]
}

// 空 IN 生成恒假条件，而不是拼出非法 SQL。
func ExampleQuery_WhereIn_empty() {
	conn := &mock.Conn{}

	sql, args := db.Table(conn, "user").WhereIn("id", []any{}).ToSQL()

	fmt.Println(sql)
	fmt.Println(args)

	// Output:
	// SELECT * FROM "user" WHERE 1 = 0
	// []
}
