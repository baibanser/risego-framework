package pgx_test

import (
	"testing"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/internal/testdb"
)

// 在真实 PostgreSQL 上验证 JOIN / GROUP BY / HAVING / 聚合 / 子查询。
//
// 这些能力只在真实库上才会暴露问题：占位符编号错位、标识符引用错误、
// HAVING 里的聚合语义、EXISTS 子查询的参数序号。
func TestJoinGroupHavingAgainstPG(t *testing.T) {
	conn := testdb.Open(t)

	// 建两张关联表：role ← user.role_id
	_, err := conn.Exec(t.Context(), `DROP TABLE IF EXISTS jg_user, jg_role CASCADE`)
	if err != nil {
		t.Fatalf("清理失败: %v", err)
	}
	_, err = conn.Exec(t.Context(), `
		CREATE TABLE jg_role (id BIGSERIAL PRIMARY KEY, name TEXT NOT NULL);
		CREATE TABLE jg_user (
			id BIGSERIAL PRIMARY KEY,
			name TEXT NOT NULL,
			role_id BIGINT REFERENCES jg_role(id),
			age INT NOT NULL DEFAULT 0
		);
	`)
	if err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	defer func() {
		_, _ = conn.Exec(t.Context(), `DROP TABLE IF EXISTS jg_user, jg_role CASCADE`)
	}()

	adminID, err := db.Table(conn, "jg_role").InsertGetID(map[string]any{"name": "admin"}, "id")
	if err != nil {
		t.Fatalf("插入 role 失败: %v", err)
	}
	userID, err := db.Table(conn, "jg_role").InsertGetID(map[string]any{"name": "user"}, "id")
	if err != nil {
		t.Fatalf("插入 role 失败: %v", err)
	}

	// 3 个 admin（其中 2 个成年），2 个 user
	for _, u := range []struct {
		name string
		role int64
		age  int
	}{
		{"alice", adminID, 30}, {"bob", adminID, 25}, {"carol", adminID, 16},
		{"dave", userID, 40}, {"eve", userID, 22},
	} {
		_, err := db.Table(conn, "jg_user").Insert(map[string]any{
			"name": u.name, "role_id": u.role, "age": u.age,
		})
		if err != nil {
			t.Fatalf("插入 user 失败: %v", err)
		}
	}

	// 1. LEFT JOIN + 字段别名
	rows, err := db.Table(conn, "jg_user").
		Alias("u").
		Field("u.name", "r.name as role_name").
		LeftJoin("jg_role r", `"u"."role_id" = "r"."id"`).
		Where("u.name", "alice").
		Select()
	if err != nil {
		t.Fatalf("JOIN 查询失败: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("JOIN 期望 1 行，实际 %d", len(rows))
	}
	if rows[0]["role_name"] != "admin" {
		t.Fatalf("JOIN 字段取值错误: %#v", rows[0])
	}

	// 2. GROUP BY + HAVING + COUNT
	rows, err = db.Table(conn, "jg_user").
		Field("role_id", "COUNT(*) as cnt").
		Group("role_id").
		Having("COUNT(*)", ">", 2).
		Select()
	if err != nil {
		t.Fatalf("GROUP BY 查询失败: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("HAVING 期望筛出 1 组（admin 有 3 人），实际 %d: %#v", len(rows), rows)
	}
	if numOf(rows[0]["cnt"]) != 3 {
		t.Fatalf("计数错误: %#v", rows[0])
	}

	// 3. 聚合函数：这三条路径各自用不同的占位符序号，容易错位
	sum, err := db.Table(conn, "jg_user").Where("role_id", adminID).Sum("age")
	if err != nil {
		t.Fatalf("SUM 失败: %v", err)
	}
	if sum != 71 { // 30+25+16
		t.Fatalf("SUM 期望 71，实际 %v", sum)
	}

	avg, err := db.Table(conn, "jg_user").Avg("age")
	if err != nil {
		t.Fatalf("AVG 失败: %v", err)
	}
	if avg < 26.5 || avg > 26.7 { // (30+25+16+40+22)/5 = 26.6
		t.Fatalf("AVG 期望 26.6，实际 %v", avg)
	}

	maxAge, err := db.Table(conn, "jg_user").Where("role_id", userID).Max("age")
	if err != nil {
		t.Fatalf("MAX 失败: %v", err)
	}
	if numOf(maxAge) != 40 {
		t.Fatalf("MAX 期望 40，实际 %v (%T)", maxAge, maxAge)
	}

	// 4. WhereLike
	rows, err = db.Table(conn, "jg_user").WhereLike("name", "%a%").Order("name").Select()
	if err != nil {
		t.Fatalf("LIKE 失败: %v", err)
	}
	// alice / carol / dave 含 'a'
	if len(rows) != 3 {
		t.Fatalf("LIKE 期望 3 行，实际 %d", len(rows))
	}

	// 5. EXISTS 子查询
	rows, err = db.Table(conn, "jg_role").
		Alias("r").
		Field("r.name").
		Where("r.id", db.Table(conn, "jg_user").Alias("u").
			Field("1").
			WhereColumn("u.role_id", "=", "r.id").
			Where("u.age", ">", 35)).
		Select()
	if err != nil {
		t.Fatalf("EXISTS 失败: %v", err)
	}
	if len(rows) != 1 || rows[0]["name"] != "user" {
		t.Fatalf("EXISTS 期望筛出 user（有 40 岁的 dave），实际 %#v", rows)
	}

	// 6. Column：取单列
	col, err := db.Table(conn, "jg_user").Order("id").Column("name")
	if err != nil {
		t.Fatalf("Column 失败: %v", err)
	}
	names, ok := col.([]any)
	if !ok || len(names) != 5 {
		t.Fatalf("Column 期望 5 个值，实际 %#v", col)
	}
	if names[0] != "alice" {
		t.Fatalf("Column 顺序错误: %#v", names)
	}

	// 7. Column 带 key：返回 map
	kv, err := db.Table(conn, "jg_user").Column("name", "id")
	if err != nil {
		t.Fatalf("Column(key) 失败: %v", err)
	}
	m, ok := kv.(map[string]any)
	if !ok || len(m) != 5 {
		t.Fatalf("Column(key) 期望 map 5 项，实际 %#v", kv)
	}

	// 8. SetInc / SetDec
	if _, err := db.Table(conn, "jg_user").Where("name", "alice").SetInc("age", 5); err != nil {
		t.Fatalf("SetInc 失败: %v", err)
	}
	age, err := db.Table(conn, "jg_user").Where("name", "alice").Value("age")
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if numOf(age) != 35 {
		t.Fatalf("SetInc 后期望 35，实际 %v (%T)", age, age)
	}

	// 9. Chunk：分块遍历
	var seen int
	err = db.Table(conn, "jg_user").Order("id").Chunk(2, func(rows []map[string]any) bool {
		seen += len(rows)
		return true
	})
	if err != nil {
		t.Fatalf("Chunk 失败: %v", err)
	}
	if seen != 5 {
		t.Fatalf("Chunk 期望遍历 5 行，实际 %d", seen)
	}

	// 10. InsertAll 批量插入
	if _, err := db.Table(conn, "jg_role").InsertAll([]map[string]any{
		{"name": "editor"}, {"name": "viewer"},
	}); err != nil {
		t.Fatalf("InsertAll 失败: %v", err)
	}
	total, err := db.Table(conn, "jg_role").Count()
	if err != nil {
		t.Fatalf("Count 失败: %v", err)
	}
	if total != 4 {
		t.Fatalf("InsertAll 后期望 4 个角色，实际 %d", total)
	}
}

// numOf 把 pgx 可能返回的几种整数类型归一成 int64，供断言使用。
func numOf(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int32:
		return int64(n)
	case int:
		return int64(n)
	case float64:
		return int64(n)
	}
	return -1
}
