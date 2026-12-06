package orm_test

import (
	"testing"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/internal/testdb"
	"github.com/baibanser/risego-framework/orm"
)

// 验证 ORM 层的 JOIN / GROUP BY / 聚合在真实 PG 上的行为。
//
// 这一步的目的不是测 SQL 字符串（db 包已经覆盖），而是确认
// 模型解码层能正确处理 JOIN 出来的额外列、以及聚合返回值类型。
func TestORMJoinAndAggregate(t *testing.T) {
	conn := testdb.Open(t)

	_, err := conn.Exec(t.Context(), `DROP TABLE IF EXISTS jg_post, jg_category CASCADE`)
	if err != nil {
		t.Fatalf("清理失败: %v", err)
	}
	_, err = conn.Exec(t.Context(), `
		CREATE TABLE jg_category (
			id BIGSERIAL PRIMARY KEY,
			name TEXT NOT NULL
		);
		CREATE TABLE jg_post (
			id BIGSERIAL PRIMARY KEY,
			title TEXT NOT NULL,
			category_id BIGINT REFERENCES jg_category(id),
			views INT NOT NULL DEFAULT 0,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
		);
	`)
	if err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	defer func() {
		_, _ = conn.Exec(t.Context(), `DROP TABLE IF EXISTS jg_post, jg_category CASCADE`)
	}()

	techID, err := db.Table(conn, "jg_category").InsertGetID(map[string]any{"name": "tech"}, "id")
	if err != nil {
		t.Fatalf("插入分类失败: %v", err)
	}
	lifeID, err := db.Table(conn, "jg_category").InsertGetID(map[string]any{"name": "life"}, "id")
	if err != nil {
		t.Fatalf("插入分类失败: %v", err)
	}

	posts := []struct {
		title string
		cat   int64
		views int
	}{
		{"Go 并发", techID, 100},
		{"Go 泛型", techID, 80},
		{"周末散步", lifeID, 20},
		{"没有分类", 0, 5},
	}
	for _, p := range posts {
		data := map[string]any{"title": p.title, "views": p.views}
		if p.cat != 0 {
			data["category_id"] = p.cat
		}
		if _, err := db.Table(conn, "jg_post").Insert(data); err != nil {
			t.Fatalf("插入文章失败: %v", err)
		}
	}

	// 1. 模型上的 LEFT JOIN：额外列不污染模型解码
	list, err := orm.Of[jgPost](conn).
		Alias("p").
		Field("p.*").
		LeftJoin("jg_category c", `"p"."category_id" = "c"."id"`).
		WhereLike("p.title", "%Go%").
		Order("p.views desc").
		Select()
	if err != nil {
		t.Fatalf("JOIN 查询失败: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("期望 2 篇 Go 文章，实际 %d", len(list))
	}
	if list[0].Title != "Go 并发" {
		t.Fatalf("排序错误: %s", list[0].Title)
	}

	// 2. 模型聚合：Sum 带条件
	sum, err := orm.Of[jgPost](conn).Where("category_id", techID).Sum("views")
	if err != nil {
		t.Fatalf("Sum 失败: %v", err)
	}
	if sum != 180 {
		t.Fatalf("Sum 期望 180，实际 %v", sum)
	}

	// 3. Group + Having：找出文章数 >= 2 的分类
	rows, err := orm.Of[jgPost](conn).
		Field("category_id", "COUNT(*) as cnt").
		WhereNotNull("category_id").
		Group("category_id").
		Having("COUNT(*)", ">=", 2).
		Select()
	if err != nil {
		t.Fatalf("Group 查询失败: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("期望 1 个分类有 >=2 篇，实际 %d", len(rows))
	}

	// 4. Column 取单列
	col, err := orm.Of[jgPost](conn).Order("views desc").Column("title")
	if err != nil {
		t.Fatalf("Column 失败: %v", err)
	}
	names, ok := col.([]any)
	if !ok || len(names) != 4 {
		t.Fatalf("Column 期望 4 个值，实际 %#v", col)
	}
	if names[0] != "Go 并发" {
		t.Fatalf("Column 排序错误: %#v", names)
	}
}

// jgPost 是测试用模型。
type jgPost struct {
	ID       int64  `db:"id"`
	Title    string `db:"title"`
	Category int64  `db:"category_id"`
	Views    int    `db:"views"`
}

// TableName 覆盖推断出的表名。
func (jgPost) TableName() string { return "jg_post" }
