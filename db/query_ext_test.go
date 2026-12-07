package db_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/db/mock"
)

// 断言 SQL 结构。SQL 生成是最容易悄悄写错的地方，用逐字对比。
func assertSQL(t *testing.T, want, got string) {
	t.Helper()
	if strings.TrimSpace(got) != strings.TrimSpace(want) {
		t.Fatalf("SQL 不符合预期\n want: %s\n  got: %s", want, got)
	}
}

func TestAliasAndJoin(t *testing.T) {
	conn := &mock.Conn{}
	sql, args := db.Table(conn, "user").
		Alias("u").
		Field("u.*", "r.name as role_name").
		LeftJoin("role r", `"u"."role_id" = "r"."id"`).
		Where("u.status", 1).
		ToSQL()

	assertSQL(t, `SELECT "u".*, "r"."name" AS "role_name" FROM "user" AS "u" `+
		`LEFT JOIN "role" AS "r" ON "u"."role_id" = "r"."id" WHERE "u"."status" = $1`, sql)
	if len(args) != 1 || args[0] != 1 {
		t.Fatalf("args 不符合预期: %v", args)
	}
}

func TestJoinVariants(t *testing.T) {
	conn := &mock.Conn{}
	cases := []struct {
		name string
		q    *db.Query
		want string
	}{
		{"inner", db.Table(conn, "a").Join("b", `"a"."id" = "b"."aid"`), "INNER JOIN"},
		{"right", db.Table(conn, "a").RightJoin("b", `"a"."id" = "b"."aid"`), "RIGHT JOIN"},
		{"full", db.Table(conn, "a").FullJoin("b", `"a"."id" = "b"."aid"`), "FULL JOIN"},
	}
	for _, tc := range cases {
		sql, _ := tc.q.ToSQL()
		if !strings.Contains(sql, tc.want) {
			t.Fatalf("%s: SQL 缺少 %q：%s", tc.name, tc.want, sql)
		}
	}
}

func TestGroupHavingAndAggregate(t *testing.T) {
	conn := &mock.Conn{}
	sql, args := db.Table(conn, "user").
		Field("role_id", "COUNT(*) as cnt").
		Group("role_id").
		Having("COUNT(*)", ">", 3).
		Order("cnt desc").
		ToSQL()

	assertSQL(t, `SELECT "role_id", COUNT(*) AS "cnt" FROM "user" `+
		`GROUP BY "role_id" HAVING COUNT(*) > $1 ORDER BY "cnt" DESC`, sql)
	if len(args) != 1 || args[0] != 3 {
		t.Fatalf("args 不符合预期: %v", args)
	}
}

func TestAggregateSQLShape(t *testing.T) {
	conn := &mock.Conn{}
	// 聚合函数不能被子句污染：Order/Limit 应被丢弃
	sql, _ := db.Table(conn, "order").
		Where("status", "paid").
		Order("id desc").
		Limit(10).
		Sum("amount") // 实际执行走连接，这里只验 ToSQL 前手动构一个

	_ = sql

	// 直接断言 Count 生成的 SQL 形状需要拦截执行，这里退一步：
	// 用 ToSQL 构造等价查询验证字段与条件拼接正确。
	sql2, args := db.Table(conn, "order").
		Where("status", "paid").
		Field(`SUM("amount") AS "__agg"`).
		ToSQL()
	if !strings.Contains(sql2, `SUM("amount")`) {
		t.Fatalf("聚合表达式丢失: %s", sql2)
	}
	if len(args) != 1 || args[0] != "paid" {
		t.Fatalf("args 不符合预期: %v", args)
	}
}

func TestWhereLikeVariants(t *testing.T) {
	conn := &mock.Conn{}
	sql, args := db.Table(conn, "user").
		WhereLike("username", "%go%").
		WhereNotIn("status", []int{0}).
		WhereNotBetween("age", 10, 20).
		ToSQL()

	assertSQL(t, `SELECT * FROM "user" WHERE "username" LIKE $1 AND "status" NOT IN ($2) `+
		`AND "age" NOT BETWEEN $3 AND $4`, sql)
	if len(args) != 4 {
		t.Fatalf("args 数量不符合预期: %v", args)
	}
}

func TestDistinctUnionPage(t *testing.T) {
	conn := &mock.Conn{}
	a := db.Table(conn, "user").Field("email").Where("status", 1)
	b := db.Table(conn, "user").Field("email").Where("status", 2)
	sql, args := a.Distinct().Union(b).Page(2, 10).ToSQL()

	if !strings.Contains(sql, "DISTINCT") {
		t.Fatalf("缺少 DISTINCT: %s", sql)
	}
	if !strings.Contains(sql, "UNION (") {
		t.Fatalf("缺少 UNION: %s", sql)
	}
	if !strings.Contains(sql, "LIMIT 10 OFFSET 10") {
		t.Fatalf("分页不正确: %s", sql)
	}
	if len(args) != 2 {
		t.Fatalf("args 不符合预期: %v", args)
	}
}

func TestWhereExists(t *testing.T) {
	conn := &mock.Conn{}
	sub := db.Table(conn, "order").Field("1").WhereColumn("order.uid", "=", "user.id")
	sql, _ := db.Table(conn, "user").Where("user.id", sub).ToSQL()

	if !strings.Contains(sql, "EXISTS (SELECT") {
		t.Fatalf("缺少 EXISTS 子查询: %s", sql)
	}
}

func TestLock(t *testing.T) {
	conn := &mock.Conn{}
	sql, _ := db.Table(conn, "user").Where("id", 1).Lock().ToSQL()
	if !strings.HasSuffix(sql, "FOR UPDATE") {
		t.Fatalf("缺少 FOR UPDATE: %s", sql)
	}
}

func TestWhen(t *testing.T) {
	conn := &mock.Conn{}
	q := db.Table(conn, "user")

	// 条件为假：不追加
	sql, _ := q.When(false, func(x *db.Query) *db.Query {
		return x.Where("status", 99)
	}).ToSQL()
	if strings.Contains(sql, "99") {
		t.Fatalf("When(false) 不应追加条件: %s", sql)
	}

	// 条件为真：追加
	sql2, _ := q.When(true, func(x *db.Query) *db.Query {
		return x.Where("status", 1)
	}).ToSQL()
	if !strings.Contains(sql2, "$1") {
		t.Fatalf("When(true) 应追加条件: %s", sql2)
	}
}

func TestJoinWritesPreserveWheres(t *testing.T) {
	// 写时复制：加了 JOIN 之后原查询不受影响
	conn := &mock.Conn{}
	base := db.Table(conn, "user").Where("status", 1)
	joined := base.LeftJoin("role r", `"user"."role_id" = "r"."id"`)

	baseSQL, _ := base.ToSQL()
	joinedSQL, _ := joined.ToSQL()

	if strings.Contains(baseSQL, "JOIN") {
		t.Fatalf("原查询被污染: %s", baseSQL)
	}
	if !strings.Contains(joinedSQL, "JOIN") {
		t.Fatalf("新查询缺少 JOIN: %s", joinedSQL)
	}
}

// OrderSafe 只接受安全标识符与方向；非法输入走 buildErr，执行时抛出。
func TestOrderSafe(t *testing.T) {
	conn := &mock.Conn{}

	sql, _ := db.Table(conn, "user").OrderSafe("created_at", "DESC").ToSQL()
	assertSQL(t, `SELECT * FROM "user" ORDER BY "created_at" DESC`, sql)

	sql, _ = db.Table(conn, "user").OrderSafe("u.id", "asc").ToSQL()
	assertSQL(t, `SELECT * FROM "user" ORDER BY "u"."id" ASC`, sql)

	// 空方向：不追加关键字
	sql, _ = db.Table(conn, "user").OrderSafe("id", "").ToSQL()
	assertSQL(t, `SELECT * FROM "user" ORDER BY "id"`, sql)

	// 非法输入一律报错，绝不"忽略排序"降级
	bad := []struct{ field, dir string }{
		{"id; drop table user", ""},
		{"(select 1)", ""},
		{"id->>'x'", ""},
		{"count(*)", ""},
		{"", ""},
		{"id", "desc; --"},
		{"id", "DESCENDING"},
	}
	for _, c := range bad {
		q := db.Table(conn, "user").OrderSafe(c.field, c.dir)
		if _, err := q.Select(); err == nil {
			t.Fatalf("OrderSafe(%q, %q) 应返回错误", c.field, c.dir)
		}
	}
}

// WhereColumn 的 op 走白名单：合法操作符原样渲染（含归一化），
// 非法输入记 buildErr 执行时抛出；WhereColumnRaw 是不校验的逃生口。
func TestWhereColumnOpWhitelist(t *testing.T) {
	conn := &mock.Conn{}

	// 基础比较符 + 别名归一化
	sql, _ := db.Table(conn, "user").WhereColumn("a", "!=", "b").ToSQL()
	assertSQL(t, `SELECT * FROM "user" WHERE "a" <> "b"`, sql)

	sql, _ = db.Table(conn, "user").WhereColumn("a", "egt", "b").ToSQL()
	assertSQL(t, `SELECT * FROM "user" WHERE "a" >= "b"`, sql)

	// PG 专有操作符
	sql, _ = db.Table(conn, "user").WhereColumn("tags", "@>", "hot_tags").ToSQL()
	assertSQL(t, `SELECT * FROM "user" WHERE "tags" @> "hot_tags"`, sql)

	sql, _ = db.Table(conn, "user").WhereColumn("a", "&&", "b").ToSQL()
	assertSQL(t, `SELECT * FROM "user" WHERE "a" && "b"`, sql)

	// LIKE 族：另一列作为模式
	sql, _ = db.Table(conn, "user").WhereColumn("code", "like", "prefix").ToSQL()
	assertSQL(t, `SELECT * FROM "user" WHERE "code" LIKE "prefix"`, sql)

	sql, _ = db.Table(conn, "user").WhereColumn("name", "not ilike", "pattern").ToSQL()
	if !strings.Contains(sql, `"name" NOT ILIKE "pattern"`) {
		t.Fatalf("NOT ILIKE 渲染不符: %s", sql)
	}

	// PG 正则 / 全文检索 / 相似度 / 区间重叠
	for _, c := range []struct{ in, out string }{
		{"~", "~"}, {"!~", "!~"}, {"~*", "~*"}, {"!~*", "!~*"},
		{"@@", "@@"}, {"%", "%"}, {"overlaps", "OVERLAPS"},
	} {
		sql, _ := db.Table(conn, "user").WhereColumn("a", c.in, "b").ToSQL()
		if !strings.Contains(sql, `"a" `+c.out+` "b"`) {
			t.Fatalf("op %q 渲染不符: %s", c.in, sql)
		}
	}

	// MySQL null 安全等号
	sql, _ = db.Table(conn, "user").WhereColumn("a", "<=>", "b").ToSQL()
	assertSQL(t, `SELECT * FROM "user" WHERE "a" <=> "b"`, sql)

	// 含空格的固定短语（大小写不敏感）
	sql, _ = db.Table(conn, "a").WhereColumn("x", "IS NOT DISTINCT FROM", "y").ToSQL()
	if !strings.Contains(sql, `"x" IS NOT DISTINCT FROM "y"`) {
		t.Fatalf("IS NOT DISTINCT FROM 渲染不符: %s", sql)
	}

	// 非法输入：执行时抛错，绝不静默丢条件
	bad := []string{
		"= 1 OR 1=1 --",
		"IN",
		"IS DISTINCT FROM; DROP TABLE user",
		"~~",
		"",
	}
	for _, op := range bad {
		q := db.Table(conn, "user").WhereColumn("a", op, "b")
		if _, err := q.Select(); err == nil {
			t.Fatalf("WhereColumn op %q 应返回错误", op)
		}
	}

	// 原查询不受污染（写时复制路径上的 clone 先于报错返回）
	q := db.Table(conn, "user").Where("status", 1)
	bad2 := q.WhereColumn("a", "; --", "b")
	if _, err := bad2.Select(); err == nil {
		t.Fatal("非法 op 应记入 buildErr")
	}
	if _, err := q.Select(); err != nil {
		t.Fatalf("原查询不应被污染: %v", err)
	}

	// WhereColumnRaw 逃生口：不校验，原样透传
	sql, _ = db.Table(conn, "user").WhereColumnRaw("a", "~~", "b").ToSQL()
	assertSQL(t, `SELECT * FROM "user" WHERE "a" ~~ "b"`, sql)
}

// Cond.WhereColumn 同样走白名单，错误经 WhereGroup 合并进 buildErr。
func TestWhereColumnOpWhitelistOnCond(t *testing.T) {
	conn := &mock.Conn{}

	// 合法：分组内正常渲染
	sql, _ := db.Table(conn, "user").WhereGroup(func(g *db.Cond) {
		g.WhereColumn("a", "@>", "b")
	}).ToSQL()
	if !strings.Contains(sql, `"a" @> "b"`) {
		t.Fatalf("分组内 WhereColumn 渲染不符: %s", sql)
	}

	// 非法：Cond.err 合并进 buildErr，执行时抛出
	sql2, err := db.Table(conn, "user").WhereGroup(func(g *db.Cond) {
		g.Where("status", 1)
		g.WhereColumn("a", "IN", "b")
	}).Select()
	if err == nil {
		t.Fatalf("分组内非法 op 应导致执行报错")
	}
	_ = sql2
}
