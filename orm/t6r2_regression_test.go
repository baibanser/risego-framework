package orm_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/db/mock"
	"github.com/baibanser/risego-framework/db/pgx"
	"github.com/baibanser/risego-framework/internal/testdb"
	"github.com/baibanser/risego-framework/orm"
)

// ── T6-R2 回归：范围错误必须透出到所有执行方法 ──────────────────────

// AGG-1 回归：Scope 拼错名时，聚合方法此前走 m.q 直连——错误静默、
// 条件全丢，SetInc 甚至生成无 WHERE 的全表 UPDATE。修复后必须报错。
func TestScopeErrSurfacesThroughAggregates(t *testing.T) {
	conn := newConn()

	for name, fn := range map[string]func() error{
		"Sum":    func() error { _, err := orm.Of[User](conn).Scope("nope").Sum("age"); return err },
		"Min":    func() error { _, err := orm.Of[User](conn).Scope("nope").Min("age"); return err },
		"Max":    func() error { _, err := orm.Of[User](conn).Scope("nope").Max("age"); return err },
		"Avg":    func() error { _, err := orm.Of[User](conn).Scope("nope").Avg("age"); return err },
		"Column": func() error { _, err := orm.Of[User](conn).Scope("nope").Column("age"); return err },
		"SetInc": func() error { _, err := orm.Of[User](conn).Scope("nope").SetInc("age"); return err },
		"SetDec": func() error { _, err := orm.Of[User](conn).Scope("nope").SetDec("age"); return err },
		"InsertMap": func() error {
			_, err := orm.Of[User](conn).Scope("nope").InsertMap(map[string]any{"name": "x"})
			return err
		},
	} {
		if err := fn(); err == nil {
			t.Errorf("%s 应透出 scope 错误，实际静默执行", name)
		}
	}

	// 关键：不能真的执行 SQL（SetInc 全表 UPDATE 是数据事故）
	if sql := conn.LastSQL(); sql != "" {
		t.Fatalf("范围错误后不应执行任何 SQL，实际: %s", sql)
	}

	// 对照：范围正常时 Sum 照常执行
	conn2 := newConn()
	if _, err := orm.Of[User](conn2).Sum("age"); err != nil {
		t.Fatalf("正常范围下 Sum 不应报错: %v", err)
	}
}

// ── T6-R2 回归：cast 配置错误报错而不是 panic ───────────────────────

type T6BoolCast struct {
	orm.Base
	ID   int64  `db:"id" pk:"true"`
	Flag string `db:"flag" cast:"bool"` // 错误配置：bool cast 配在 string 字段
}

func TestCastBoolWrongKindReturnsError(t *testing.T) {
	conn := &mock.Conn{
		Columns: []string{"id", "flag"},
		Data:    [][]any{{int64(1), "1"}},
	}

	// decode：修复前 panic（reflect: SetBool on string Value）
	u, err := orm.Of[T6BoolCast](conn).Find()
	if err == nil {
		t.Fatalf("cast bool 配在 string 字段应报错，实际解码成功: %+v", u)
	}
	if !strings.Contains(err.Error(), "bool cast needs a bool field") {
		t.Fatalf("错误信息应指明类型不符: %v", err)
	}

	// encode：Save 路径同样报错而不是 panic
	m := orm.Of[T6BoolCast](conn)
	c := &T6BoolCast{Flag: "yes"}
	if err := m.Create(c); err == nil {
		t.Fatalf("encode 方向同样应报错")
	}
}

// ── T6-R2 回归：ToMap 输出已预载关联（对齐 TP toArray）──────────────

func setupB5Tables(t *testing.T, conn *pgx.Conn) {
	t.Helper()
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
}

func TestToMapIncludesPreloadedRelations(t *testing.T) {
	conn := testdb.Open(t)
	setupB5Tables(t, conn)

	p1 := &B5Parent{Name: "甲"}
	p2 := &B5Parent{Name: "乙"}
	pm := orm.Of[B5Parent](conn)
	for _, p := range []*B5Parent{p1, p2} {
		if err := pm.Create(p); err != nil {
			t.Fatal(err)
		}
	}
	cm := orm.Of[B5Child](conn)
	if err := cm.Create(&B5Child{ParentID: p1.ID, Label: "子一"}); err != nil {
		t.Fatal(err)
	}
	if err := cm.Create(&B5Child{ParentID: p1.ID, Label: "子二"}); err != nil {
		t.Fatal(err)
	}

	list, err := orm.Of[B5Parent](conn).With("children").Select()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("应查到 2 个父记录，实际 %d", len(list))
	}

	mm := list[0].ToMap()
	raw, ok := mm["children"]
	if !ok {
		t.Fatalf("ToMap 应包含预载关联 children: %#v", mm)
	}
	children, ok := raw.([]any)
	if !ok {
		t.Fatalf("children 应输出为切片，实际 %T", raw)
	}
	if len(children) != 2 {
		t.Fatalf("甲应有 2 条子记录，实际 %d", len(children))
	}
	for _, c := range children {
		if _, ok := c.(map[string]any); !ok {
			t.Fatalf("关联子模型应递归转 map，实际 %T", c)
		}
	}

	// 没有子记录的父：空切片而不是缺键
	mm2 := list[1].ToMap()
	if v, ok := mm2["children"].([]any); !ok || len(v) != 0 {
		t.Fatalf("无子记录的父应输出空切片，实际 %#v", mm2["children"])
	}
}

// Hidden 应同样覆盖关联键。
func TestToMapRelationRespectsHidden(t *testing.T) {
	conn := testdb.Open(t)
	setupB5Tables(t, conn)

	p := &B5Parent{Name: "甲"}
	if err := orm.Of[B5Parent](conn).Create(p); err != nil {
		t.Fatal(err)
	}
	if err := orm.Of[B5Child](conn).Create(&B5Child{ParentID: p.ID, Label: "子"}); err != nil {
		t.Fatal(err)
	}

	list, err := orm.Of[B5Parent](conn).With("children").Hidden("children").Select()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) == 0 {
		t.Fatal("应查到记录")
	}
	if _, ok := list[0].ToMap()["children"]; ok {
		t.Fatal("Hidden 后关联不应出现在 ToMap")
	}
}
