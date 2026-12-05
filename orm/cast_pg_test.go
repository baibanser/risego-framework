package orm_test

import (
	"context"
	"testing"

	"github.com/baibanser/risego-framework/db/pgx"
	"github.com/baibanser/risego-framework/internal/testdb"
	"github.com/baibanser/risego-framework/orm"
)

// Doc 用 jsonb 存任意结构，用 text 存逗号分隔的数组。
type Doc struct {
	orm.Base
	ID   int64          `db:"id" pk:"true"`
	Meta map[string]any `db:"meta" cast:"json"`
	Tags []string       `db:"tags" cast:"array"`
}

func setupDoc(t *testing.T, conn *pgx.Conn) {
	t.Helper()
	ctx := context.Background()

	_, _ = conn.Exec(ctx, `DROP TABLE IF EXISTS "doc"`)
	if _, err := conn.Exec(ctx, `CREATE TABLE "doc" (
		"id"   bigserial PRIMARY KEY,
		"meta" jsonb NOT NULL DEFAULT '{}'::jsonb,
		"tags" text NOT NULL DEFAULT ''
	)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), `DROP TABLE IF EXISTS "doc"`)
	})
}

// jsonb 与逗号数组在真实库上的往返。
func TestCastRoundTripAgainstPG(t *testing.T) {
	conn := testdb.Open(t)
	setupDoc(t, conn)

	m := orm.Of[Doc](conn)

	d := &Doc{
		Meta: map[string]any{"name": "报告", "level": 3},
		Tags: []string{"a", "b", "c"},
	}
	if err := m.Create(d); err != nil {
		t.Fatalf("写入失败: %v", err)
	}

	got, err := m.Where("id", d.ID).Find()
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if got.Meta["name"] != "报告" {
		t.Fatalf("jsonb 往返失败: %#v", got.Meta)
	}
	if len(got.Tags) != 3 || got.Tags[2] != "c" {
		t.Fatalf("array 往返失败: %#v", got.Tags)
	}

	// 修改后保存（脏检查 + 编码）
	got.Meta["level"] = 9
	if err := got.Save(); err != nil {
		t.Fatalf("更新失败: %v", err)
	}

	reloaded, _ := m.Where("id", d.ID).Find()
	if reloaded.Meta["level"] != float64(9) {
		t.Fatalf("jsonb 更新失败: %#v", reloaded.Meta)
	}
}

// 复杂条件里用到了 cast 字段的查询（jsonb 路径）。
func TestCastFieldQuery(t *testing.T) {
	conn := testdb.Open(t)
	setupDoc(t, conn)

	m := orm.Of[Doc](conn)
	for _, meta := range []map[string]any{
		{"kind": "a"}, {"kind": "b"},
	} {
		if err := m.Create(&Doc{Meta: meta}); err != nil {
			t.Fatal(err)
		}
	}

	n, err := m.WhereRaw(`"meta"->>'kind' = $1`, "a").Count()
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("jsonb 条件查询应有 1 条，实际 %d", n)
	}
}
