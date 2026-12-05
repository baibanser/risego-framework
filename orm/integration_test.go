package orm_test

import (
	"context"
	"errors"
	"testing"

	"github.com/baibanser/risego-framework/db/pgx"
	"github.com/baibanser/risego-framework/internal/testdb"
	"github.com/baibanser/risego-framework/orm"
)

// Product 是集成测试用的模型。表名按约定推断为 product。
type Product struct {
	orm.Base
	ID    int64   `db:"id" pk:"true"`
	Name  string  `db:"name"`
	Price float64 `db:"price"`
	Stock int     `db:"stock"`
}

func setupProduct(t *testing.T, conn *pgx.Conn) {
	t.Helper()
	ctx := context.Background()

	if _, err := conn.Exec(ctx, `DROP TABLE IF EXISTS "product"`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `CREATE TABLE "product" (
		"id"    bigserial PRIMARY KEY,
		"name"  text NOT NULL DEFAULT '',
		"price" double precision NOT NULL DEFAULT 0,
		"stock" integer NOT NULL DEFAULT 0
	)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), `DROP TABLE IF EXISTS "product"`)
	})
}

// 完整生命周期：Create → Find → 改字段 → Save → Delete，全部走真实数据库。
func TestModelCRUDAgainstPG(t *testing.T) {
	conn := testdb.Open(t)
	setupProduct(t, conn)

	m := orm.Of[Product](conn)

	// 1. 新建，主键回填
	p := &Product{Name: "苹果", Price: 5.5, Stock: 10}
	if err := m.Create(p); err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	if p.ID <= 0 {
		t.Fatalf("主键未回填: %d", p.ID)
	}
	if !p.Exists() {
		t.Fatal("创建后应标记为已存在")
	}

	// 2. 查询
	got, err := m.Where("id", p.ID).Find()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if got == nil {
		t.Fatal("应查到记录")
	}
	if got.Name != "苹果" || got.Price != 5.5 || got.Stock != 10 {
		t.Fatalf("字段解码不符: %+v", *got)
	}

	// 3. 改字段后 Save（自动 UPDATE）
	got.Name = "红苹果"
	got.Stock = 8
	if err := got.Save(); err != nil {
		t.Fatalf("保存失败: %v", err)
	}

	reloaded, err := m.Where("id", p.ID).Find()
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Name != "红苹果" || reloaded.Stock != 8 {
		t.Fatalf("更新未生效: %+v", *reloaded)
	}

	// 4. 计数与列表
	if n, err := m.Count(); err != nil || n != 1 {
		t.Fatalf("计数异常: n=%d err=%v", n, err)
	}

	list, err := m.Order("id desc").Select()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "红苹果" {
		t.Fatalf("列表结果不符: %d", len(list))
	}

	// 5. 删除
	if err := got.Delete(); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if got.Exists() {
		t.Fatal("删除后应标记为不存在")
	}
	if n, _ := m.Count(); n != 0 {
		t.Fatalf("删除后应为 0，实际 %d", n)
	}
}

// 查询不到时返回 nil（对应 ThinkPHP 的 find() 返回 null）。
func TestModelFindNotFound(t *testing.T) {
	conn := testdb.Open(t)
	setupProduct(t, conn)

	p, err := orm.Of[Product](conn).Where("id", 999999).Find()
	if err != nil {
		t.Fatal(err)
	}
	if p != nil {
		t.Fatalf("不应查到记录: %+v", *p)
	}
}

// 事务：把 Tx 直接当 db.Conn 用，出错自动回滚。
func TestModelInTransaction(t *testing.T) {
	conn := testdb.Open(t)
	setupProduct(t, conn)
	ctx := context.Background()

	sentinel := errors.New("rollback please")
	err := conn.Transaction(ctx, func(tx *pgx.Tx) error {
		m := orm.Of[Product](tx)
		if err := m.Create(&Product{Name: "临时", Price: 1}); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("应原样返回业务错误: %v", err)
	}

	if n, _ := orm.Of[Product](conn).Count(); n != 0 {
		t.Fatalf("回滚后应为 0，实际 %d", n)
	}

	// 提交路径
	if err := conn.Transaction(ctx, func(tx *pgx.Tx) error {
		return orm.Of[Product](tx).Create(&Product{Name: "持久", Price: 2})
	}); err != nil {
		t.Fatal(err)
	}
	if n, _ := orm.Of[Product](conn).Count(); n != 1 {
		t.Fatalf("提交后应为 1，实际 %d", n)
	}
}

// 多条件查询 + 批量插入，验证构造器与模型协作。
func TestModelQueryChain(t *testing.T) {
	conn := testdb.Open(t)
	setupProduct(t, conn)

	m := orm.Of[Product](conn)
	for _, p := range []*Product{
		{Name: "a", Price: 1, Stock: 0},
		{Name: "b", Price: 2, Stock: 5},
		{Name: "c", Price: 3, Stock: 9},
	} {
		if err := m.Create(p); err != nil {
			t.Fatal(err)
		}
	}

	list, err := m.Where("stock", ">", 0).Where("price", "<=", 2).Select()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "b" {
		t.Fatalf("条件查询不符: %d %+v", len(list), list)
	}

	n, err := m.WhereIn("name", []string{"a", "c"}).Count()
	if err != nil || n != 2 {
		t.Fatalf("IN 查询不符: n=%d err=%v", n, err)
	}
}
