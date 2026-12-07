package orm_test

import (
	"testing"

	"github.com/baibanser/risego-framework/internal/testdb"
	"github.com/baibanser/risego-framework/orm"
)

// ── B4/B5 回归模型 ──────────────────────────────────────────────────

type B5Parent struct {
	orm.Base
	ID   int64  `db:"id" pk:"true"`
	Name string `db:"name"`
}

func (p *B5Parent) Children() *orm.HasMany[B5Child] {
	return orm.HasManyOf[B5Child](p, "children", "parent_id", "id")
}

type B5Child struct {
	orm.Base
	orm.SoftDeletes
	ID       int64  `db:"id" pk:"true"`
	ParentID int64  `db:"parent_id"`
	Label    string `db:"label"`
}

func (c *B5Child) Parent() *orm.BelongsTo[B5Parent] {
	return orm.BelongsToOf[B5Parent](c, "parent", "parent_id", "id")
}

// B4 回归：WithTrashed/OnlyTrashed 只动软删除条件，链上业务条件必须保留。
// 此前的实现是整棵重建查询（n.q = db.Table(...)），Where 全部丢失——
// 「租户过滤 + WithTrashed」直接变成全表越权读。
func TestWithTrashedKeepsChainedConditions(t *testing.T) {
	conn := testdb.Open(t)
	setupArticle(t, conn)

	m := orm.Of[Article](conn)
	a1 := &Article{Title: "保留甲"}
	a2 := &Article{Title: "保留乙"}
	a3 := &Article{Title: "已删除"}
	for _, a := range []*Article{a1, a2, a3} {
		if err := m.Create(a); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := m.Where("id", a3.ID).Find()
	if err := got.Delete(); err != nil {
		t.Fatal(err)
	}

	// 带业务条件 + WithTrashed：条件必须保留（老实现会返回全部 3 条）
	n, err := orm.Of[Article](conn).Where("title", "like", "保留%").WithTrashed().Count()
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("WithTrashed 丢条件了：like 条件下应只剩 2 条，实际 %d", n)
	}

	// 带业务条件 + OnlyTrashed
	n, err = orm.Of[Article](conn).Where("title", "like", "保留%").OnlyTrashed().Count()
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("OnlyTrashed 丢条件了：like 条件下已删除区应为 0，实际 %d", n)
	}

	// OnlyTrashed 不带条件：能精确定位那条已删除
	n, err = orm.Of[Article](conn).OnlyTrashed().Count()
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("OnlyTrashed 应只有 1 条，实际 %d", n)
	}
}

// B5.1 回归：悬空外键的 WithCount 返回 0（此前无条件返回 1）。
func TestWithCountDanglingBelongsTo(t *testing.T) {
	conn := testdb.Open(t)
	ctx := t.Context()
	_, _ = conn.Exec(ctx, `DROP TABLE IF EXISTS b5_parent, b5_child CASCADE`)
	if _, err := conn.Exec(ctx, `
		CREATE TABLE b5_parent (id BIGSERIAL PRIMARY KEY, name TEXT NOT NULL);
		CREATE TABLE b5_child (
			id BIGSERIAL PRIMARY KEY,
			parent_id BIGINT NOT NULL,
			label TEXT NOT NULL,
			deleted_at TIMESTAMPTZ NULL
		)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = conn.Exec(ctx, `DROP TABLE IF EXISTS b5_parent, b5_child CASCADE`) })

	// 悬空外键：parent_id = 999 指向不存在的父记录
	child := &B5Child{ParentID: 999, Label: "孤儿"}
	if err := orm.Of[B5Child](conn).Create(child); err != nil {
		t.Fatal(err)
	}

	rows, err := orm.Of[B5Child](conn).Where("id", child.ID).WithCount("parent").Select()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("应有 1 行，实际 %d", len(rows))
	}
	if got := rows[0].RelationCount("parent"); got != 0 {
		t.Fatalf("悬空外键的 WithCount 应为 0（此前硬编码 1），实际 %d", got)
	}
}

// B5.2 回归：WithCount 与 preload 的软删除口径一致。
func TestWithCountRespectsSoftDelete(t *testing.T) {
	conn := testdb.Open(t)
	ctx := t.Context()
	_, _ = conn.Exec(ctx, `DROP TABLE IF EXISTS b5_parent, b5_child CASCADE`)
	if _, err := conn.Exec(ctx, `
		CREATE TABLE b5_parent (id BIGSERIAL PRIMARY KEY, name TEXT NOT NULL);
		CREATE TABLE b5_child (
			id BIGSERIAL PRIMARY KEY,
			parent_id BIGINT NOT NULL,
			label TEXT NOT NULL,
			deleted_at TIMESTAMPTZ NULL
		)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = conn.Exec(ctx, `DROP TABLE IF EXISTS b5_parent, b5_child CASCADE`) })

	p := &B5Parent{Name: "甲"}
	if err := orm.Of[B5Parent](conn).Create(p); err != nil {
		t.Fatal(err)
	}
	c1 := &B5Child{ParentID: p.ID, Label: "活着的"}
	c2 := &B5Child{ParentID: p.ID, Label: "删掉的"}
	m := orm.Of[B5Child](conn)
	for _, c := range []*B5Child{c1, c2} {
		if err := m.Create(c); err != nil {
			t.Fatal(err)
		}
	}
	trashed, err := m.Where("id", c2.ID).Find()
	if err != nil {
		t.Fatal(err)
	}
	if err := trashed.Delete(); err != nil {
		t.Fatal(err)
	}

	// 计数口径 = preload 口径：软删除的不算
	rows, err := orm.Of[B5Parent](conn).Where("id", p.ID).WithCount("children").Select()
	if err != nil {
		t.Fatal(err)
	}
	if got := rows[0].RelationCount("children"); got != 1 {
		t.Fatalf("软删除子记录不应计入 WithCount（此前计入），实际 %d", got)
	}

	// preload 同一口径：1 条
	got, err := orm.Of[B5Parent](conn).Where("id", p.ID).With("children").Find()
	if err != nil {
		t.Fatal(err)
	}
	childrenAny, ok := got.Relation("children")
	if !ok {
		t.Fatal("children 关联未预载")
	}
	children := childrenAny.([]*B5Child)
	if len(children) != 1 {
		t.Fatalf("preload 应只有 1 条（与计数一致），实际 %d", len(children))
	}
}
