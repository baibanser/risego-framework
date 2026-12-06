package schemainspect_test

import (
	"context"
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/internal/modelgen"
	"github.com/baibanser/risego-framework/internal/schemainspect"
	"github.com/baibanser/risego-framework/internal/testdb"
)

const setupSQL = `
DROP TABLE IF EXISTS inspect_child;
DROP TABLE IF EXISTS inspect_parent;

CREATE TABLE inspect_parent (
    id         BIGSERIAL PRIMARY KEY,
    name       VARCHAR(50) NOT NULL,
    nickname   VARCHAR(50),
    score      INT,
    meta       JSONB,
    amount     NUMERIC(12,2) NOT NULL DEFAULT 0,
    tags       TEXT[],
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at TIMESTAMPTZ
);

CREATE TABLE inspect_child (
    id        BIGSERIAL PRIMARY KEY,
    parent_id BIGINT NOT NULL REFERENCES inspect_parent(id),
    body      TEXT NOT NULL
);
`

func TestInspectAgainstPG(t *testing.T) {
	conn := testdb.Open(t)
	ctx := context.Background()

	if _, err := conn.Exec(ctx, setupSQL); err != nil {
		t.Fatal(err)
	}

	s, err := schemainspect.Inspect(ctx, conn, "public")
	if err != nil {
		t.Fatal(err)
	}

	parent, ok := s.Table("inspect_parent")
	if !ok {
		t.Fatal("未扫描到 inspect_parent")
	}

	byName := map[string]schemainspect.Column{}
	for _, c := range parent.Columns {
		byName[c.Name] = c
	}

	if len(parent.Columns) != 9 {
		t.Fatalf("字段数不符，实际 %d: %#v", len(parent.Columns), byName)
	}
	if !byName["id"].PK {
		t.Fatal("id 应为主键")
	}
	if byName["name"].Nullable {
		t.Fatal("name 是 NOT NULL")
	}
	if !byName["nickname"].Nullable {
		t.Fatal("nickname 应可空")
	}
	if byName["meta"].UDT != "jsonb" {
		t.Fatalf("meta 类型应为 jsonb，实际 %s", byName["meta"].UDT)
	}
	if byName["tags"].UDT != "_text" {
		t.Fatalf("tags 应为 _text 数组，实际 %s", byName["tags"].UDT)
	}
	if !byName["deleted_at"].Nullable {
		t.Fatal("deleted_at 应可空")
	}

	fks := s.ForeignKeysOf("inspect_child")
	if len(fks) != 1 {
		t.Fatalf("外键数量不符: %#v", fks)
	}
	if fks[0].FromColumn != "parent_id" || fks[0].ToTable != "inspect_parent" || fks[0].ToColumn != "id" {
		t.Fatalf("外键内容不符: %#v", fks[0])
	}
}

// 扫描结果直接喂给生成器，产物必须可编译且结构正确。
func TestInspectThenGenerate(t *testing.T) {
	conn := testdb.Open(t)
	ctx := context.Background()

	if _, err := conn.Exec(ctx, setupSQL); err != nil {
		t.Fatal(err)
	}

	s, err := schemainspect.Inspect(ctx, conn, "public")
	if err != nil {
		t.Fatal(err)
	}

	// 只保留这两张表，避免库里其他表干扰断言
	var kept []schemainspect.Table
	for _, tb := range s.Tables {
		if tb.Name == "inspect_parent" || tb.Name == "inspect_child" {
			kept = append(kept, tb)
		}
	}
	s.Tables = kept

	files, err := modelgen.Generate(s, modelgen.Options{Package: "model"})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("应生成 2 个文件，实际 %d", len(files))
	}

	parentSrc := ""
	for _, f := range files {
		if f.Path == "inspect_parent.go" {
			parentSrc = string(f.Content)
		}
	}
	if parentSrc == "" {
		t.Fatal("缺少 inspect_parent.go")
	}

	checks := []string{
		"type InspectParent struct",
		"orm.SoftDeletes", // deleted_at
		"*string",         // 可空 nickname
		"*int",            // 可空 score
		"map[string]any",  // jsonb
		`cast:"json"`,
		"[]string", // text[]
		"func (m *InspectParent) InspectChilds() *orm.HasMany[InspectChild]", // 反向 hasMany
	}
	for _, want := range checks {
		if !strings.Contains(parentSrc, want) {
			t.Fatalf("生成结果缺少 %q:\n%s", want, parentSrc)
		}
	}

	// 表名 inspect_parent 与类型名 InspectParent 的 snake 一致，不需要 TableName
	if strings.Contains(parentSrc, "TableName") {
		t.Fatalf("表名与类型名一致时不应生成 TableName:\n%s", parentSrc)
	}

	// 子表应有 belongsTo
	childSrc := ""
	for _, f := range files {
		if f.Path == "inspect_child.go" {
			childSrc = string(f.Content)
		}
	}
	if !strings.Contains(childSrc, "func (m *InspectChild) Parent() *orm.BelongsTo[InspectParent]") {
		t.Fatalf("子表缺少 belongsTo:\n%s", childSrc)
	}
}
