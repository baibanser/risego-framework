package pgx_test

import (
	"context"
	"testing"
	"time"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/db/pgx"
	"github.com/baibanser/risego-framework/internal/testdb"
)

// 验证查询构造器在真实 PostgreSQL 上的行为——
// 这一步会暴露占位符编号、标识符引用、时间函数等所有只在真实库上才会炸的问题。
func TestQueryBuilderAgainstPG(t *testing.T) {
	conn := testdb.Open(t)

	table := createProductTable(t, conn, "q_product")
	defer dropProductTable(t, conn, table)

	q := db.Table(conn, table)

	// 1. INSERT ... RETURNING
	id1, err := q.InsertGetID(map[string]any{
		"name": "苹果", "price": 5.5, "stock": 10,
	}, "id")
	if err != nil {
		t.Fatalf("插入失败: %v", err)
	}
	if id1 <= 0 {
		t.Fatalf("主键未回填: %d", id1)
	}

	id2, err := q.InsertGetID(map[string]any{
		"name": "香蕉", "price": 3.0, "stock": 0,
	}, "id")
	if err != nil {
		t.Fatalf("插入失败: %v", err)
	}

	// 2. Find + 条件
	row, err := q.Where("id", id1).Find()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if row == nil || row["name"] != "苹果" {
		t.Fatalf("查询结果不符: %#v", row)
	}

	// 3. WhereIn + Order + Limit
	rows, err := q.WhereIn("id", []int64{id1, id2}).Order("price desc").Select()
	if err != nil {
		t.Fatalf("IN 查询失败: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("期望 2 行，实际 %d", len(rows))
	}
	if rows[0]["name"] != "苹果" {
		t.Fatalf("排序失败: %#v", rows[0])
	}

	// 4. Count
	n, err := q.Where("stock", ">", 0).Count()
	if err != nil {
		t.Fatalf("计数失败: %v", err)
	}
	if n != 1 {
		t.Fatalf("计数 want 1 got %d", n)
	}

	// 5. Update
	affected, err := q.Where("id", id2).Update(map[string]any{"stock": 99})
	if err != nil {
		t.Fatalf("更新失败: %v", err)
	}
	if affected != 1 {
		t.Fatalf("影响行数 want 1 got %d", affected)
	}

	// 6. WhereTime（今天）
	todayCount, err := q.WhereTime("created_at", "today").Count()
	if err != nil {
		t.Fatalf("WhereTime 失败: %v", err)
	}
	if todayCount != 2 {
		t.Fatalf("今天应有 2 行，实际 %d", todayCount)
	}

	// 7. 空 IN 恒假——不能拼出非法 SQL
	empty, err := q.WhereIn("id", []int64{}).Count()
	if err != nil {
		t.Fatalf("空 IN 失败: %v", err)
	}
	if empty != 0 {
		t.Fatalf("空 IN 应返回 0，实际 %d", empty)
	}

	// 8. Delete
	deleted, err := q.Where("id", id1).Delete()
	if err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("删除行数 want 1 got %d", deleted)
	}
}

// 复杂条件：嵌套分组 + 多参数，验证 $n 编号在生成时连续无冲突。
func TestNestedWhereAgainstPG(t *testing.T) {
	conn := testdb.Open(t)

	table := createProductTable(t, conn, "q_nested")
	defer dropProductTable(t, conn, table)

	q := db.Table(conn, table)
	for _, p := range []struct {
		name  string
		price float64
		stock int
	}{
		{"a", 1, 1}, {"b", 2, 0}, {"c", 3, 5}, {"d", 4, 0},
	} {
		if _, err := q.InsertGetID(map[string]any{"name": p.name, "price": p.price, "stock": p.stock}, "id"); err != nil {
			t.Fatal(err)
		}
	}

	// (stock = 0 OR stock > 3) AND price >= 2  → b, c, d
	rows, err := q.
		Where("price", ">=", 2).
		WhereGroup(func(g *db.Cond) {
			g.Where("stock", 0).WhereOr("stock", ">", 3)
		}).
		Order("price asc").
		Select()
	if err != nil {
		t.Fatalf("嵌套条件失败: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("期望 3 行，实际 %d: %#v", len(rows), rows)
	}
	if rows[2]["name"] != "d" {
		t.Fatalf("排序不符: %#v", rows)
	}
}

// JSONB：验证 ->> 取值和 @> 包含查询在真实库上的表现。
func TestJSONBAgainstPG(t *testing.T) {
	conn := testdb.Open(t)
	ctx := context.Background()

	table := "q_jsonb"
	if _, err := conn.Exec(ctx, `DROP TABLE IF EXISTS "`+table+`"`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `CREATE TABLE "`+table+`" (
		"id" bigserial PRIMARY KEY,
		"data" jsonb NOT NULL DEFAULT '{}'::jsonb
	)`); err != nil {
		t.Fatal(err)
	}
	defer dropProductTable(t, conn, table)

	q := db.Table(conn, table)
	if _, err := q.Insert(map[string]any{
		"data": `{"name":"张三","tags":["a","b"]}`,
	}); err != nil {
		t.Fatal(err)
	}

	// ->> 取标量
	val, err := q.Value(`"data"->>'name'`)
	if err != nil {
		t.Fatalf("JSON 取值失败: %v", err)
	}
	if val != "张三" {
		t.Fatalf("JSON 取值不符: %v", val)
	}

	// @> 包含查询
	n, err := db.Table(conn, table).
		WhereRaw(`"data" @> $1::jsonb`, `{"name":"张三"}`).
		Count()
	if err != nil {
		t.Fatalf("JSON 包含查询失败: %v", err)
	}
	if n != 1 {
		t.Fatalf("包含查询 want 1 got %d", n)
	}
}

// ── 辅助 ────────────────────────────────────────────────────────────

func createProductTable(t *testing.T, conn *pgx.Conn, name string) string {
	t.Helper()
	ctx := context.Background()

	if _, err := conn.Exec(ctx, `DROP TABLE IF EXISTS "`+name+`"`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `CREATE TABLE "`+name+`" (
		"id"         bigserial PRIMARY KEY,
		"name"       text NOT NULL DEFAULT '',
		"price"      double precision NOT NULL DEFAULT 0,
		"stock"      integer NOT NULL DEFAULT 0,
		"created_at" timestamptz NOT NULL DEFAULT now()
	)`); err != nil {
		t.Fatal(err)
	}
	return name
}

func dropProductTable(t *testing.T, conn *pgx.Conn, name string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := conn.Exec(ctx, `DROP TABLE IF EXISTS "`+name+`"`); err != nil {
		t.Logf("清理表 %s 失败: %v", name, err)
	}
}
