package orm_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/db/pgx"
	"github.com/baibanser/risego-framework/internal/testdb"
	"github.com/baibanser/risego-framework/orm"
)

// ── 模型：带查询范围与搜索器 ────────────────────────────────────────

type ScArticle struct {
	orm.Base
	ID       int64  `db:"id" pk:"true"`
	Title    string `db:"title"`
	Status   int    `db:"status"`
	AuthorID int64  `db:"author_id"`
}

// ScopePublished 只取已发布（status = 1）。
func (a *ScArticle) ScopePublished(q *orm.Model[ScArticle]) *orm.Model[ScArticle] {
	return q.Where("status", 1)
}

// ScopeByAuthor 只看某个作者，参数形式演示范围如何接收动态条件。
func (a *ScArticle) ScopeByAuthor(q *orm.Model[ScArticle], authorID int64) *orm.Model[ScArticle] {
	return q.Where("author_id", authorID)
}

// ScopeRecent 最近 5 条。
func (a *ScArticle) ScopeRecent(q *orm.Model[ScArticle]) *orm.Model[ScArticle] {
	return q.Order("id DESC").Limit(5)
}

// SearchTitle 标题模糊搜索；空值时不加条件。
func (a *ScArticle) SearchTitle(q *orm.Model[ScArticle], v string, all map[string]string) *orm.Model[ScArticle] {
	if v == "" {
		return q
	}
	return q.WhereLike("title", "%"+v+"%")
}

// SearchStatus 状态精确匹配；非法值忽略。
func (a *ScArticle) SearchStatus(q *orm.Model[ScArticle], v string, all map[string]string) *orm.Model[ScArticle] {
	if v == "" {
		return q
	}
	if v == "1" || v == "0" {
		return q.Where("status", v)
	}
	return q
}

func setupScope(t *testing.T) *pgx.Conn {
	t.Helper()
	conn := testdb.Open(t)

	for _, sql := range []string{
		`DROP TABLE IF EXISTS sc_article`,
		`CREATE TABLE sc_article (
			id BIGSERIAL PRIMARY KEY,
			title TEXT NOT NULL,
			status INT NOT NULL,
			author_id BIGINT NOT NULL
		)`,
		`INSERT INTO sc_article (title, status, author_id) VALUES
			('go 入门', 1, 1),
			('go 进阶', 1, 1),
			('php 入门', 1, 2),
			('草稿一号', 0, 1),
			('草稿二号', 0, 2)`,
	} {
		if _, err := conn.Exec(t.Context(), sql); err != nil {
			t.Fatalf("初始化失败 (%s): %v", sql, err)
		}
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(t.Context(), `DROP TABLE IF EXISTS sc_article`)
	})
	return conn
}

// 单个范围。
func TestScopeSingle(t *testing.T) {
	conn := setupScope(t)

	list, err := orm.Of[ScArticle](conn).Scope("published").Order("id").Select()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("published 应有 3 条，实际 %d", len(list))
	}
	for _, a := range list {
		if a.Status != 1 {
			t.Fatalf("范围未生效: status=%d", a.Status)
		}
	}
}

// 多个范围用逗号分隔。
func TestScopeMultiple(t *testing.T) {
	conn := setupScope(t)

	list, err := orm.Of[ScArticle](conn).Scope("published").ScopeArgs("byAuthor", 1).Order("id").Select()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	// author_id=1 且 status=1：go 入门、go 进阶
	if len(list) != 2 {
		t.Fatalf("应有 2 条，实际 %d", len(list))
	}
}

// 带排序与 limit 的范围。
func TestScopeWithOrderLimit(t *testing.T) {
	conn := setupScope(t)

	list, err := orm.Of[ScArticle](conn).Scope("recent").Select()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if len(list) != 5 {
		t.Fatalf("recent 应限制 5 条，实际 %d", len(list))
	}
	// 按 id DESC
	if list[0].ID < list[len(list)-1].ID {
		t.Fatalf("排序未生效")
	}
}

// 范围名拼错必须报错，不能静默返回全部。
func TestScopeUnknownName(t *testing.T) {
	conn := setupScope(t)

	_, err := orm.Of[ScArticle](conn).Scope("nonexistent").Select()
	if err == nil {
		t.Fatal("未知范围应报错")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Fatalf("错误信息应说明找不到: %v", err)
	}
}

// 未知范围在 Count / Find / Paginate 上也应报错。
func TestScopeUnknownNameAllEntrypoints(t *testing.T) {
	conn := setupScope(t)

	if _, err := orm.Of[ScArticle](conn).Scope("bogus").Count(); err == nil {
		t.Fatal("Count 应报错")
	}
	if _, err := orm.Of[ScArticle](conn).Scope("bogus").Find(); err == nil {
		t.Fatal("Find 应报错")
	}
	if _, err := orm.Of[ScArticle](conn).Scope("bogus").Paginate(1, 10); err == nil {
		t.Fatal("Paginate 应报错")
	}
}

// 搜索器：有值时生效。
func TestSearchWithValue(t *testing.T) {
	conn := setupScope(t)

	list, err := orm.Of[ScArticle](conn).Search(map[string]string{"title": "go"}).Order("id").Select()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("应匹配 2 条，实际 %d", len(list))
	}
}

// 搜索器：值缺失时不加条件。
func TestSearchEmptyValue(t *testing.T) {
	conn := setupScope(t)

	list, err := orm.Of[ScArticle](conn).Search(map[string]string{"title": ""}).Select()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if len(list) != 5 {
		t.Fatalf("空搜索条件应返回全部 5 条，实际 %d", len(list))
	}
}

// 无对应搜索器的字段应静默跳过（page/sort 这类参数很常见）。
func TestSearchUnknownFieldIgnored(t *testing.T) {
	conn := setupScope(t)

	list, err := orm.Of[ScArticle](conn).
		Search(map[string]string{"page": "2", "sort": "id", "title": "php"}).
		Select()
	if err != nil {
		t.Fatalf("未知搜索字段不应报错: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("title=php 应匹配 1 条，实际 %d", len(list))
	}
}

// 多个搜索条件叠加。
func TestSearchMultipleFields(t *testing.T) {
	conn := setupScope(t)

	list, err := orm.Of[ScArticle](conn).
		Search(map[string]string{"title": "go", "status": "1"}).
		Order("id").
		Select()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("应有 2 条，实际 %d", len(list))
	}
}

// 搜索器 + 范围组合，这是后台列表页最常见的写法。
func TestSearchAndScopeCombined(t *testing.T) {
	conn := setupScope(t)

	list, err := orm.Of[ScArticle](conn).
		Scope("published").
		Search(map[string]string{"title": "go"}).
		Order("id").
		Select()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("应有 2 条，实际 %d", len(list))
	}
}

// 范围与手写 Where 可以混用，条件是 AND 关系。
func TestScopeWithManualWhere(t *testing.T) {
	conn := setupScope(t)

	list, err := orm.Of[ScArticle](conn).
		Scope("published").
		Where("author_id", 2).
		Select()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if len(list) != 1 || list[0].Title != "php 入门" {
		t.Fatalf("结果错误: %d 条", len(list))
	}
}

// Paginate 与范围配合时，总数也应是范围内的总数。
func TestScopeWithPaginate(t *testing.T) {
	conn := setupScope(t)

	page, err := orm.Of[ScArticle](conn).Scope("published").Paginate(1, 2)
	if err != nil {
		t.Fatalf("分页失败: %v", err)
	}
	if page.Total != 3 {
		t.Fatalf("总数应为范围内 3 条，实际 %d", page.Total)
	}
	if len(page.Items) != 2 {
		t.Fatalf("本页应 2 条，实际 %d", len(page.Items))
	}
}

// 参数个数不符应报错，而不是静默零值。
func TestScopeArgsWrongCount(t *testing.T) {
	conn := setupScope(t)

	// byAuthor 需要一个参数
	_, err := orm.Of[ScArticle](conn).ScopeArgs("byAuthor").Select()
	if err == nil {
		t.Fatal("缺参数应报错")
	}

	// published 不需要参数
	_, err = orm.Of[ScArticle](conn).ScopeArgs("published", 1).Select()
	if err == nil {
		t.Fatal("多传参数应报错")
	}
}

// 数值参数宽松转换：传 int 给 int64 参数应当可用。
func TestScopeArgsNumericConvert(t *testing.T) {
	conn := setupScope(t)

	list, err := orm.Of[ScArticle](conn).ScopeArgs("byAuthor", 2).Select()
	if err != nil {
		t.Fatalf("int 应能转成 int64: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("作者 2 应有 2 篇，实际 %d", len(list))
	}
}

// 类型完全不可转换时应报错。
func TestScopeArgsWrongType(t *testing.T) {
	conn := setupScope(t)

	_, err := orm.Of[ScArticle](conn).ScopeArgs("byAuthor", "not-a-number").Select()
	if err == nil {
		t.Fatal("字符串传给 int64 参数应报错")
	}
}
