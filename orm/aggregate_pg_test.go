package orm_test

import (
	"math"
	"testing"

	"github.com/baibanser/risego-framework/db/pgx"
	"github.com/baibanser/risego-framework/internal/testdb"
	"github.com/baibanser/risego-framework/orm"
)

// ── 模型 ────────────────────────────────────────────────────────────

type AggCustomer struct {
	orm.Base
	ID   int64  `db:"id" pk:"true"`
	Name string `db:"name"`
}

func (c *AggCustomer) Orders() *orm.HasMany[AggOrder] {
	return orm.HasManyOf[AggOrder](c, "orders", "customer_id", "id")
}

type AggOrder struct {
	orm.Base
	ID         int64   `db:"id" pk:"true"`
	CustomerID int64   `db:"customer_id"`
	Amount     float64 `db:"amount"`
	Qty        int64   `db:"qty"`
}

// ── 建表 ────────────────────────────────────────────────────────────

func setupAgg(t *testing.T) *pgx.Conn {
	t.Helper()
	conn := testdb.Open(t)

	for _, sql := range []string{
		`DROP TABLE IF EXISTS agg_order`,
		`DROP TABLE IF EXISTS agg_customer`,
		`CREATE TABLE agg_customer (id BIGSERIAL PRIMARY KEY, name TEXT NOT NULL)`,
		`CREATE TABLE agg_order (
			id BIGSERIAL PRIMARY KEY,
			customer_id BIGINT NOT NULL,
			amount NUMERIC(10,2) NOT NULL,
			qty INT NOT NULL
		)`,
		// 客户 1 有三张订单：100 + 200 + 300 = 600，最大 300，最小 100，平均 200
		`INSERT INTO agg_customer (name) VALUES ('alice'), ('bob'), ('carol')`,
		`INSERT INTO agg_order (customer_id, amount, qty) VALUES
			(1, 100.00, 1),
			(1, 200.00, 2),
			(1, 300.00, 3),
			(2, 50.00, 5)`,
	} {
		if _, err := conn.Exec(t.Context(), sql); err != nil {
			t.Fatalf("初始化失败 (%s): %v", sql, err)
		}
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(t.Context(), `DROP TABLE IF EXISTS agg_order`)
		_, _ = conn.Exec(t.Context(), `DROP TABLE IF EXISTS agg_customer`)
	})
	return conn
}

// 核心聚合：SUM/MAX/MIN/AVG 的结果必须与手算一致。
func TestWithSumMaxMinAvg(t *testing.T) {
	conn := setupAgg(t)

	list, err := orm.Of[AggCustomer](conn).
		WithSum("orders", "amount").
		WithMax("orders", "amount").
		WithMin("orders", "amount").
		WithAvg("orders", "amount").
		Field("id", "name").
		Order("id").
		Select()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("应返回 3 个客户，实际 %d", len(list))
	}

	alice := list[0]
	if got := alice.RelationSum("orders", "amount"); math.Abs(got-600) > 0.001 {
		t.Fatalf("alice 订单总额应为 600，实际 %v", got)
	}
	if got := alice.RelationMax("orders", "amount"); math.Abs(got-300) > 0.001 {
		t.Fatalf("alice 最大金额应为 300，实际 %v", got)
	}
	if got := alice.RelationMin("orders", "amount"); math.Abs(got-100) > 0.001 {
		t.Fatalf("alice 最小金额应为 100，实际 %v", got)
	}
	if got := alice.RelationAvg("orders", "amount"); math.Abs(got-200) > 0.001 {
		t.Fatalf("alice 平均金额应为 200，实际 %v", got)
	}

	// bob 只有一张
	bob := list[1]
	if got := bob.RelationSum("orders", "amount"); math.Abs(got-50) > 0.001 {
		t.Fatalf("bob 总额应为 50，实际 %v", got)
	}

	// carol 没有订单：聚合值应为 0（不是 NULL 导致的异常）
	carol := list[2]
	if got := carol.RelationSum("orders", "amount"); got != 0 {
		t.Fatalf("无订单的客户聚合应为 0，实际 %v", got)
	}
}

// 聚合字段应出现在 ToMap 输出里，键名与 TP 一致。
func TestWithSumInToMap(t *testing.T) {
	conn := setupAgg(t)

	list, err := orm.Of[AggCustomer](conn).
		WithSum("orders", "amount").
		Where("id", 1).
		Select()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}

	m := list[0].ToMap()
	v, ok := m["orders_sum_amount"]
	if !ok {
		t.Fatalf("ToMap 缺少 orders_sum_amount，实际键: %v", keysOf(m))
	}
	if f, isFloat := v.(float64); !isFloat || math.Abs(f-600) > 0.001 {
		t.Fatalf("orders_sum_amount 应为 600，实际 %v (%T)", v, v)
	}
}

// 同一关联聚合多个字段时互不覆盖。
func TestWithSumMultipleColumns(t *testing.T) {
	conn := setupAgg(t)

	list, err := orm.Of[AggCustomer](conn).
		WithSum("orders", "amount").
		WithSum("orders", "qty").
		Where("id", 1).
		Select()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}

	c := list[0]
	if got := c.RelationSum("orders", "amount"); math.Abs(got-600) > 0.001 {
		t.Fatalf("amount 汇总错误: %v", got)
	}
	if got := c.RelationSum("orders", "qty"); math.Abs(got-6) > 0.001 {
		t.Fatalf("qty 汇总错误: %v", got)
	}
}

// 与 WithCount 同时使用不互相干扰。
func TestWithSumAndCount(t *testing.T) {
	conn := setupAgg(t)

	list, err := orm.Of[AggCustomer](conn).
		WithCount("orders").
		WithSum("orders", "amount").
		Where("id", 1).
		Select()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}

	c := list[0]
	if got := c.RelationCount("orders"); got != 3 {
		t.Fatalf("条数应为 3，实际 %d", got)
	}
	if got := c.RelationSum("orders", "amount"); math.Abs(got-600) > 0.001 {
		t.Fatalf("总额应为 600，实际 %v", got)
	}
}

// 聚合不改动原始查询条件：筛选后的父集仍应只返回筛中的记录。
func TestWithSumRespectsWhere(t *testing.T) {
	conn := setupAgg(t)

	list, err := orm.Of[AggCustomer](conn).
		WithSum("orders", "amount").
		Where("name", "bob").
		Select()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("应返回 1 条，实际 %d", len(list))
	}
	if got := list[0].RelationSum("orders", "amount"); math.Abs(got-50) > 0.001 {
		t.Fatalf("bob 总额应为 50，实际 %v", got)
	}
}

// 关联名拼错必须报错，而不是静默返回 0。
func TestWithSumUnknownRelation(t *testing.T) {
	conn := setupAgg(t)

	_, err := orm.Of[AggCustomer](conn).WithSum("nonexistent", "amount").Select()
	if err == nil {
		t.Fatal("拼错的关联名应报错")
	}
}

// 字段名注入必须被拦截——列名会拼进 SQL，占位符救不了。
func TestWithSumInjectionRejected(t *testing.T) {
	conn := setupAgg(t)

	for _, bad := range []string{
		"amount) FROM agg_customer; DROP TABLE agg_order; --",
		"amount); DROP TABLE agg_order; --",
		"*",
		"",
	} {
		_, err := orm.Of[AggCustomer](conn).WithSum("orders", bad).Select()
		if err == nil {
			t.Fatalf("非法列名 %q 应被拒绝", bad)
		}
	}

	// 表还在（没被注入干掉）
	if _, err := orm.Of[AggOrder](conn).Count(); err != nil {
		t.Fatalf("表被破坏了: %v", err)
	}
}

// 空结果集时聚合不应 panic。
func TestWithSumEmptyResult(t *testing.T) {
	conn := setupAgg(t)

	list, err := orm.Of[AggCustomer](conn).
		WithSum("orders", "amount").
		Where("id", 99999).
		Select()
	if err != nil {
		t.Fatalf("空结果不应报错: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("应为空，实际 %d", len(list))
	}
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
