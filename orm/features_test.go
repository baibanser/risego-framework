package orm_test

import (
	"context"
	"testing"
	"time"

	"github.com/baibanser/risego-framework/db/pgx"
	"github.com/baibanser/risego-framework/internal/testdb"
	"github.com/baibanser/risego-framework/orm"
)

// Article 带自动时间戳与软删除。
type Article struct {
	orm.Base
	orm.SoftDeletes
	ID        int64     `db:"id" pk:"true"`
	Title     string    `db:"title"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

func setupArticle(t *testing.T, conn *pgx.Conn) {
	t.Helper()
	ctx := context.Background()

	_, _ = conn.Exec(ctx, `DROP TABLE IF EXISTS "article"`)
	if _, err := conn.Exec(ctx, `CREATE TABLE "article" (
		"id"         bigserial PRIMARY KEY,
		"title"      text NOT NULL DEFAULT '',
		"created_at" timestamptz NOT NULL DEFAULT now(),
		"updated_at" timestamptz NOT NULL DEFAULT now(),
		"deleted_at" timestamptz
	)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), `DROP TABLE IF EXISTS "article"`)
	})
}

// 自动时间戳：创建时写入，更新时刷新。
func TestTimestamps(t *testing.T) {
	conn := testdb.Open(t)
	setupArticle(t, conn)

	m := orm.Of[Article](conn)

	a := &Article{Title: "第一篇"}
	if err := m.Create(a); err != nil {
		t.Fatal(err)
	}
	if a.CreatedAt.IsZero() || a.UpdatedAt.IsZero() {
		t.Fatalf("时间戳未自动填充: %+v", a)
	}

	created := a.CreatedAt
	time.Sleep(20 * time.Millisecond)

	got, err := m.Where("id", a.ID).Find()
	if err != nil {
		t.Fatal(err)
	}
	got.Title = "改过的标题"
	if err := got.Save(); err != nil {
		t.Fatal(err)
	}

	reloaded, _ := m.Where("id", a.ID).Find()
	if reloaded.Title != "改过的标题" {
		t.Fatalf("更新未生效: %q", reloaded.Title)
	}
	if !reloaded.UpdatedAt.After(created) {
		t.Fatalf("updated_at 未刷新: created=%v updated=%v", created, reloaded.UpdatedAt)
	}
}

// 脏检查：没有改动时 Save 不产生 UPDATE（updated_at 也不变）。
func TestDirtyCheckSkipsNoopSave(t *testing.T) {
	conn := testdb.Open(t)
	setupArticle(t, conn)

	m := orm.Of[Article](conn)
	a := &Article{Title: "不变"}
	if err := m.Create(a); err != nil {
		t.Fatal(err)
	}

	got, _ := m.Where("id", a.ID).Find()
	before := got.UpdatedAt
	time.Sleep(20 * time.Millisecond)

	if err := got.Save(); err != nil {
		t.Fatal(err)
	}

	after, _ := m.Where("id", a.ID).Find()
	if !after.UpdatedAt.Equal(before) {
		t.Fatalf("无变更时不应刷新时间戳: before=%v after=%v", before, after.UpdatedAt)
	}
}

// 软删除：默认查询排除已删除记录，WithTrashed / OnlyTrashed / Restore 可用。
func TestSoftDelete(t *testing.T) {
	conn := testdb.Open(t)
	setupArticle(t, conn)

	m := orm.Of[Article](conn)

	a1 := &Article{Title: "留下"}
	a2 := &Article{Title: "删掉"}
	for _, a := range []*Article{a1, a2} {
		if err := m.Create(a); err != nil {
			t.Fatal(err)
		}
	}

	got, _ := m.Where("id", a2.ID).Find()
	if err := got.Delete(); err != nil {
		t.Fatal(err)
	}
	if !got.Trashed() {
		t.Fatal("删除后应标记为已删除")
	}

	// 默认排除
	if n, _ := m.Count(); n != 1 {
		t.Fatalf("默认查询应排除软删除，实际 %d", n)
	}
	// 包含已删除
	if n, _ := m.WithTrashed().Count(); n != 2 {
		t.Fatalf("WithTrashed 应返回 2，实际 %d", n)
	}
	// 只看已删除
	if n, _ := m.OnlyTrashed().Count(); n != 1 {
		t.Fatalf("OnlyTrashed 应返回 1，实际 %d", n)
	}
	// 默认查不到
	if p, _ := m.Where("id", a2.ID).Find(); p != nil {
		t.Fatal("软删除记录不应被默认查询找到")
	}
	// WithTrashed 能查到
	if p, _ := m.WithTrashed().Where("id", a2.ID).Find(); p == nil {
		t.Fatal("WithTrashed 应能查到软删除记录")
	}

	// 恢复
	deleted, _ := m.WithTrashed().Where("id", a2.ID).Find()
	if err := deleted.Restore(); err != nil {
		t.Fatal(err)
	}
	if n, _ := m.Count(); n != 2 {
		t.Fatalf("恢复后应为 2，实际 %d", n)
	}
	if deleted.Trashed() {
		t.Fatal("恢复后不应标记为已删除")
	}
}

// 未嵌入 SoftDeletes 的模型 Delete 仍然是物理删除。
func TestHardDeleteWithoutSoftDeletes(t *testing.T) {
	conn := testdb.Open(t)
	setupProduct(t, conn)

	m := orm.Of[Product](conn)
	p := &Product{Name: "硬删", Price: 1}
	if err := m.Create(p); err != nil {
		t.Fatal(err)
	}
	if err := p.Delete(); err != nil {
		t.Fatal(err)
	}

	// 物理删除后，即使用原生 SQL 也查不到
	table := "product"
	var n int
	rows, err := conn.Query(context.Background(), `SELECT count(*) FROM "`+table+`"`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	rows.Next()
	_ = rows.Scan(&n)
	if n != 0 {
		t.Fatalf("硬删除后应为 0 行，实际 %d", n)
	}
}
