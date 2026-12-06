package orm_test

import (
	"testing"

	"github.com/baibanser/risego-framework/db/pgx"
	"github.com/baibanser/risego-framework/internal/testdb"
	"github.com/baibanser/risego-framework/orm"
)

// ── 模型：游标迭代 ──────────────────────────────────────────────────

type CurPost struct {
	orm.Base
	ID     int64  `db:"id" pk:"true"`
	Title  string `db:"title"`
	Status int    `db:"status"`
}

func (p *CurPost) TableName() string { return "cur_post" }

func (p *CurPost) ScopePublished(q *orm.Model[CurPost]) *orm.Model[CurPost] {
	return q.Where("status", 1)
}

func setupCursor(t *testing.T) *pgx.Conn {
	t.Helper()
	conn := testdb.Open(t)
	for _, sql := range []string{
		`DROP TABLE IF EXISTS cur_post`,
		`CREATE TABLE cur_post (
			id BIGSERIAL PRIMARY KEY,
			title TEXT NOT NULL,
			status INT NOT NULL
		)`,
		`INSERT INTO cur_post (title, status) VALUES
			('一', 1), ('二', 1), ('三', 1), ('草稿', 0)`,
	} {
		if _, err := conn.Exec(t.Context(), sql); err != nil {
			t.Fatalf("初始化失败 (%s): %v", sql, err)
		}
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(t.Context(), `DROP TABLE IF EXISTS cur_post`)
	})
	return conn
}

// Cursor 逐行产出全部记录，与 Select 结果一致。
func TestCursorAllRows(t *testing.T) {
	conn := setupCursor(t)

	var titles []string
	for row, err := range orm.Of[CurPost](conn).Order("id asc").Cursor() {
		if err != nil {
			t.Fatalf("迭代出错: %v", err)
		}
		titles = append(titles, row.Title)
	}
	if len(titles) != 4 {
		t.Fatalf("应有 4 行，得到 %d: %v", len(titles), titles)
	}
	if titles[0] != "一" || titles[3] != "草稿" {
		t.Fatalf("顺序应与 Order 一致: %v", titles)
	}
}

// 条件过滤在游标下生效。
func TestCursorWithWhere(t *testing.T) {
	conn := setupCursor(t)

	count := 0
	for _, err := range orm.Of[CurPost](conn).Where("status", 1).Cursor() {
		if err != nil {
			t.Fatalf("迭代出错: %v", err)
		}
		count++
	}
	if count != 3 {
		t.Fatalf("status=1 应 3 行，得到 %d", count)
	}
}

// 提前 break 安全退出（不泄漏连接、无 panic）。
func TestCursorEarlyBreak(t *testing.T) {
	conn := setupCursor(t)

	seen := 0
	for _, err := range orm.Of[CurPost](conn).Order("id asc").Cursor() {
		if err != nil {
			t.Fatalf("迭代出错: %v", err)
		}
		seen++
		if seen == 2 {
			break
		}
	}
	if seen != 2 {
		t.Fatalf("应在 2 行处退出，实际 %d", seen)
	}

	// break 之后连接仍可用——证明结果集被正确关闭
	var n int
	if err := conn.QueryRow(t.Context(), "SELECT count(*) FROM cur_post").Scan(&n); err != nil {
		t.Fatalf("break 后连接应可用: %v", err)
	}
	if n != 4 {
		t.Fatalf("表数据不应受影响: %d", n)
	}
}

// 全局范围在游标下生效（用显式 Scope 验证；全局范围的叠加逻辑
// 由 prepareQuery 统一承担，已在 globalscope 批次覆盖）。
func TestCursorGlobalScope(t *testing.T) {
	conn := setupCursor(t)

	count := 0
	for _, err := range orm.Of[CurPost](conn).Scope("published").Cursor() {
		if err != nil {
			t.Fatalf("迭代出错: %v", err)
		}
		count++
	}
	if count != 3 {
		t.Fatalf("Scope published 应 3 行，得到 %d", count)
	}
}

// 范围名拼错在迭代时报错（错误通过迭代器传出）。
func TestCursorScopeError(t *testing.T) {
	conn := setupCursor(t)

	for _, err := range orm.Of[CurPost](conn).Scope("nope").Cursor() {
		if err == nil {
			t.Fatal("拼错的范围名应报错")
		}
		return // 第一个（也是唯一一个）错误值即可
	}
	t.Fatal("应至少产出一次错误")
}
