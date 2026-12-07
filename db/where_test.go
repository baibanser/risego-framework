package db_test

import (
	"reflect"
	"testing"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/db/mock"
)

// S2：验证 Where 变参解析与 SQL 生成。
// 这张表就是「TP 心智 → RiseGo SQL」的契约，M3 接 pgx 后必须保持不变。
func TestWhereParsing(t *testing.T) {
	cases := []struct {
		name string
		call func(*db.Query) *db.Query
		sql  string
		args []any
	}{
		{
			name: "等值",
			call: func(q *db.Query) *db.Query { return q.Where("id", 1) },
			sql:  `SELECT * FROM "user" WHERE "id" = $1`,
			args: []any{1},
		},
		{
			name: "显式运算符",
			call: func(q *db.Query) *db.Query { return q.Where("age", ">", 18) },
			sql:  `SELECT * FROM "user" WHERE "age" > $1`,
			args: []any{18},
		},
		{
			name: "运算符别名 egt",
			call: func(q *db.Query) *db.Query { return q.Where("age", "egt", 18) },
			sql:  `SELECT * FROM "user" WHERE "age" >= $1`,
			args: []any{18},
		},
		{
			name: "切片自动转 IN",
			call: func(q *db.Query) *db.Query { return q.Where("id", []int{1, 2, 3}) },
			sql:  `SELECT * FROM "user" WHERE "id" IN ($1, $2, $3)`,
			args: []any{1, 2, 3},
		},
		{
			name: "WhereIn",
			call: func(q *db.Query) *db.Query { return q.WhereIn("id", []int64{7, 8}) },
			sql:  `SELECT * FROM "user" WHERE "id" IN ($1, $2)`,
			args: []any{int64(7), int64(8)},
		},
		{
			name: "空 IN 恒假",
			call: func(q *db.Query) *db.Query { return q.WhereIn("id", []int{}) },
			sql:  `SELECT * FROM "user" WHERE 1 = 0`,
			args: nil,
		},
		{
			name: "map 批量",
			call: func(q *db.Query) *db.Query { return q.Where(map[string]any{"name": "a", "age": 1}) },
			sql:  `SELECT * FROM "user" WHERE ("age" = $1 AND "name" = $2)`,
			args: []any{1, "a"},
		},
		{
			name: "括号分组",
			call: func(q *db.Query) *db.Query {
				return q.WhereGroup(func(g *db.Cond) {
					g.Where("a", 1).WhereOr("b", 2)
				})
			},
			sql:  `SELECT * FROM "user" WHERE ("a" = $1 OR "b" = $2)`,
			args: []any{1, 2},
		},
		{
			name: "WhereXor 顶层连接（PG 无 XOR 关键字，展开为布尔等价式）",
			call: func(q *db.Query) *db.Query { return q.Where("a", 1).WhereXor("b", 2) },
			sql:  `SELECT * FROM "user" WHERE (( ( "a" = $1 ) AND NOT ( "b" = $2 )) OR (( NOT ( "a" = $1 )) AND ( "b" = $2 )))`,
			args: []any{1, 2},
		},
		{
			name: "BETWEEN",
			call: func(q *db.Query) *db.Query { return q.WhereBetween("created_at", "2026-01-01", "2026-02-01") },
			sql:  `SELECT * FROM "user" WHERE "created_at" BETWEEN $1 AND $2`,
			args: []any{"2026-01-01", "2026-02-01"},
		},
		{
			name: "IS NULL",
			call: func(q *db.Query) *db.Query { return q.WhereNull("deleted_at") },
			sql:  `SELECT * FROM "user" WHERE "deleted_at" IS NULL`,
			args: nil,
		},
		{
			name: "LIKE",
			call: func(q *db.Query) *db.Query { return q.Where("name", "like", "%张%") },
			sql:  `SELECT * FROM "user" WHERE "name" LIKE $1`,
			args: []any{"%张%"},
		},
		{
			name: "组合条件",
			call: func(q *db.Query) *db.Query {
				return q.Where("status", 1).Where("age", ">=", 18).Order("id desc").Limit(10, 20)
			},
			sql:  `SELECT * FROM "user" WHERE "status" = $1 AND "age" >= $2 ORDER BY "id" DESC LIMIT 10 OFFSET 20`,
			args: []any{1, 18},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			q := c.call(db.Table(&mock.Conn{}, "user"))
			sql, args := q.ToSQL()
			if sql != c.sql {
				t.Fatalf("SQL 不符合预期\nwant: %s\n got: %s", c.sql, sql)
			}
			if !reflect.DeepEqual(args, c.args) && !(len(args) == 0 && len(c.args) == 0) {
				t.Fatalf("args 不符合预期\nwant: %#v\n got: %#v", c.args, args)
			}
		})
	}
}

// 非法用法必须显式报错，而不是静默生成错误 SQL。
func TestWhereErrors(t *testing.T) {
	cases := []struct {
		name string
		call func(*db.Query) *db.Query
	}{
		{"缺少值", func(q *db.Query) *db.Query { return q.Where("id") }},
		{"非法运算符", func(q *db.Query) *db.Query { return q.Where("id", "hack; drop", 1) }},
		{"IN 传非切片", func(q *db.Query) *db.Query { return q.Where("id", "in", 1) }},
		{"BETWEEN 参数个数不对", func(q *db.Query) *db.Query { return q.Where("t", "between", []any{1}) }},
		{"不支持的类型", func(q *db.Query) *db.Query { return q.Where(123, 1) }},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			q := c.call(db.Table(&mock.Conn{}, "user"))
			if q.Err() == nil {
				t.Fatal("期望得到错误，实际为 nil")
			}
			if _, err := q.Find(); err == nil {
				t.Fatal("执行时应返回错误")
			}
		})
	}
}

// 写时复制：链式调用不能污染上游查询。
func TestChainImmutability(t *testing.T) {
	conn := &mock.Conn{}
	base := db.Table(conn, "user")
	withWhere := base.Where("id", 1)

	baseSQL, _ := base.ToSQL()
	whereSQL, _ := withWhere.ToSQL()

	if baseSQL != `SELECT * FROM "user"` {
		t.Fatalf("上游查询被污染: %s", baseSQL)
	}
	if whereSQL != `SELECT * FROM "user" WHERE "id" = $1` {
		t.Fatalf("下游查询异常: %s", whereSQL)
	}
}

func TestInsertUpdateDelete(t *testing.T) {
	conn := &mock.Conn{InsertID: 9, Affected: 1}

	id, err := db.Table(conn, "user").InsertGetID(map[string]any{"name": "a", "age": 1}, "id")
	if err != nil {
		t.Fatal(err)
	}
	if id != 9 {
		t.Fatalf("期望 id=9，实际 %d", id)
	}
	if want := `INSERT INTO "user" ("age", "name") VALUES ($1, $2) RETURNING "id"`; conn.LastSQL() != want {
		t.Fatalf("INSERT SQL 不符合预期\nwant: %s\n got: %s", want, conn.LastSQL())
	}

	if _, err := db.Table(conn, "user").Where("id", 9).Update(map[string]any{"name": "b"}); err != nil {
		t.Fatal(err)
	}
	if want := `UPDATE "user" SET "name" = $1 WHERE "id" = $2`; conn.LastSQL() != want {
		t.Fatalf("UPDATE SQL 不符合预期\nwant: %s\n got: %s", want, conn.LastSQL())
	}

	if _, err := db.Table(conn, "user").Where("id", 9).Delete(); err != nil {
		t.Fatal(err)
	}
	if want := `DELETE FROM "user" WHERE "id" = $1`; conn.LastSQL() != want {
		t.Fatalf("DELETE SQL 不符合预期\nwant: %s\n got: %s", want, conn.LastSQL())
	}
}
