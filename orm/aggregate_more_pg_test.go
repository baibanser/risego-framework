package orm_test

import (
	"math"
	"testing"

	"github.com/baibanser/risego-framework/db/pgx"
	"github.com/baibanser/risego-framework/internal/testdb"
	"github.com/baibanser/risego-framework/orm"
)

// 多对多与通过关联的聚合都要 join 中间表。
//
// 这两类最容易写错：如果没有 join 中间表，而是直接把子表按外键分组，
// 聚合结果会因为「中间表每个关系一行」而偏大或偏小，
// 且数字看起来还在合理范围里——很难靠肉眼发现。

type BtnShop struct {
	orm.Base
	ID   int64  `db:"id" pk:"true"`
	Name string `db:"name"`
}

func (s *BtnShop) Items() *orm.BelongsToMany[BtnItem] {
	return orm.BelongsToManyOf[BtnItem](s, "items", "btn_shop_item", "shop_id", "item_id")
}

type BtnItem struct {
	orm.Base
	ID    int64   `db:"id" pk:"true"`
	Name  string  `db:"name"`
	Price float64 `db:"price"`
}

type TruShop struct {
	orm.Base
	ID   int64  `db:"id" pk:"true"`
	Name string `db:"name"`
}

// Sales 走 shop → branch → sale 的通过关联。
func (s *TruShop) Sales() *orm.HasManyThrough[TruSale] {
	return orm.HasManyThroughOf[TruSale](s, "sales", "tru_branch", "shop_id", "branch_id")
}

type TruSale struct {
	orm.Base
	ID       int64   `db:"id" pk:"true"`
	BranchID int64   `db:"branch_id"`
	Amount   float64 `db:"amount"`
}

func setupBtn(t *testing.T) *pgx.Conn {
	t.Helper()
	conn := testdb.Open(t)

	for _, sql := range []string{
		`DROP TABLE IF EXISTS btn_shop_item`,
		`DROP TABLE IF EXISTS btn_item`,
		`DROP TABLE IF EXISTS btn_shop`,
		`CREATE TABLE btn_shop (id BIGSERIAL PRIMARY KEY, name TEXT NOT NULL)`,
		`CREATE TABLE btn_item (id BIGSERIAL PRIMARY KEY, name TEXT NOT NULL, price NUMERIC(10,2) NOT NULL)`,
		`CREATE TABLE btn_shop_item (shop_id BIGINT NOT NULL, item_id BIGINT NOT NULL)`,
		`INSERT INTO btn_shop (name) VALUES ('s1'), ('s2')`,
		`INSERT INTO btn_item (name, price) VALUES ('a', 10), ('b', 20), ('c', 30)`,
		// s1 挂了 a、b；s2 挂了 b、c
		`INSERT INTO btn_shop_item (shop_id, item_id) VALUES (1,1), (1,2), (2,2), (2,3)`,
	} {
		if _, err := conn.Exec(t.Context(), sql); err != nil {
			t.Fatalf("初始化失败 (%s): %v", sql, err)
		}
	}
	t.Cleanup(func() {
		for _, tb := range []string{"btn_shop_item", "btn_item", "btn_shop"} {
			_, _ = conn.Exec(t.Context(), `DROP TABLE IF EXISTS `+tb)
		}
	})
	return conn
}

// 多对多聚合：s1 的 item 总价 = 10 + 20 = 30；s2 = 20 + 30 = 50。
func TestWithSumBelongsToMany(t *testing.T) {
	conn := setupBtn(t)

	list, err := orm.Of[BtnShop](conn).
		WithSum("items", "price").
		WithCount("items").
		Order("id").
		Select()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("应返回 2 个店铺，实际 %d", len(list))
	}

	if got := list[0].RelationSum("items", "price"); math.Abs(got-30) > 0.001 {
		t.Fatalf("s1 总价应为 30，实际 %v", got)
	}
	if got := list[0].RelationCount("items"); got != 2 {
		t.Fatalf("s1 应有 2 件商品，实际 %d", got)
	}

	if got := list[1].RelationSum("items", "price"); math.Abs(got-50) > 0.001 {
		t.Fatalf("s2 总价应为 50，实际 %v", got)
	}
}

// 多对多聚合的 MAX / AVG 也要正确。
func TestWithMaxAvgBelongsToMany(t *testing.T) {
	conn := setupBtn(t)

	list, err := orm.Of[BtnShop](conn).
		WithMax("items", "price").
		WithAvg("items", "price").
		Where("id", 1).
		Select()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}

	s := list[0]
	if got := s.RelationMax("items", "price"); math.Abs(got-20) > 0.001 {
		t.Fatalf("s1 最高价应为 20，实际 %v", got)
	}
	if got := s.RelationAvg("items", "price"); math.Abs(got-15) > 0.001 {
		t.Fatalf("s1 均价应为 15，实际 %v", got)
	}
}

func setupTru(t *testing.T) *pgx.Conn {
	t.Helper()
	conn := testdb.Open(t)

	for _, sql := range []string{
		`DROP TABLE IF EXISTS tru_sale`,
		`DROP TABLE IF EXISTS tru_branch`,
		`DROP TABLE IF EXISTS tru_shop`,
		`CREATE TABLE tru_shop (id BIGSERIAL PRIMARY KEY, name TEXT NOT NULL)`,
		`CREATE TABLE tru_branch (id BIGSERIAL PRIMARY KEY, shop_id BIGINT NOT NULL, name TEXT NOT NULL)`,
		`CREATE TABLE tru_sale (id BIGSERIAL PRIMARY KEY, branch_id BIGINT NOT NULL, amount NUMERIC(10,2) NOT NULL)`,
		`INSERT INTO tru_shop (name) VALUES ('shop1'), ('shop2')`,
		`INSERT INTO tru_branch (shop_id, name) VALUES (1,'b1'), (1,'b2'), (2,'b3')`,
		// shop1 的两个分店：100 + 200 + 300 = 600
		`INSERT INTO tru_sale (branch_id, amount) VALUES (1,100),(1,200),(2,300),(3,400)`,
	} {
		if _, err := conn.Exec(t.Context(), sql); err != nil {
			t.Fatalf("初始化失败 (%s): %v", sql, err)
		}
	}
	t.Cleanup(func() {
		for _, tb := range []string{"tru_sale", "tru_branch", "tru_shop"} {
			_, _ = conn.Exec(t.Context(), `DROP TABLE IF EXISTS `+tb)
		}
	})
	return conn
}

// 通过关联聚合：shop1 跨两个分店，总额 = 100+200+300 = 600。
//
// 这条测试的价值在于「跨两层」——少 join 一次中间表的话，
// 会退化为按 branch 分组，结果会变成某个分店的数字而不是全店。
func TestWithSumHasManyThrough(t *testing.T) {
	conn := setupTru(t)

	list, err := orm.Of[TruShop](conn).
		WithSum("sales", "amount").
		WithCount("sales").
		Order("id").
		Select()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("应返回 2 个门店，实际 %d", len(list))
	}

	if got := list[0].RelationSum("sales", "amount"); math.Abs(got-600) > 0.001 {
		t.Fatalf("shop1 总额应为 600（跨两个分店），实际 %v", got)
	}
	if got := list[0].RelationCount("sales"); got != 3 {
		t.Fatalf("shop1 应有 3 笔销售，实际 %d", got)
	}

	if got := list[1].RelationSum("sales", "amount"); math.Abs(got-400) > 0.001 {
		t.Fatalf("shop2 总额应为 400，实际 %v", got)
	}
}
