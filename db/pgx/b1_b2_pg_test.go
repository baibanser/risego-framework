package pgx_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/db/pgx"
	"github.com/baibanser/risego-framework/internal/testdb"
)

// 审查报告 B1/B2 的真实库执行回归：SQL 契约测试验证不了方言能力——
// 占位符冲突（B1）和 XOR 非法语法（B2）都是结构正确、执行才炸的。
func setupB1B2(t *testing.T) {
	t.Helper()
	conn := testdb.Open(t)
	ctx := t.Context()
	_, _ = conn.Exec(ctx, `DROP TABLE IF EXISTS b1_user, b1_order CASCADE`)
	if _, err := conn.Exec(ctx, `
		CREATE TABLE b1_user (id BIGSERIAL PRIMARY KEY, status INT NOT NULL, name TEXT NOT NULL);
		CREATE TABLE b1_order (id BIGSERIAL PRIMARY KEY, uid BIGINT NOT NULL, amount INT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = conn.Exec(ctx, `DROP TABLE IF EXISTS b1_user, b1_order CASCADE`) })

	if _, err := conn.Exec(ctx, `
		INSERT INTO b1_user (status, name) VALUES
			(1, '活跃'), (1, '活跃二'), (0, '停用');
		INSERT INTO b1_order (uid, amount) VALUES (1, 200), (1, 50), (2, 150)`); err != nil {
		t.Fatal(err)
	}
}

// B1：外层有参数 + EXISTS 子查询有参数 —— 占位符续接后真实执行。
// 修复前生成两个 $1，pgx 报 "expected 1 arguments, got 2"。
func TestB1ExistsWithOuterParams(t *testing.T) {
	conn := testdb.Open(t)
	setupB1B2(t)

	rows, err := db.Table(conn, "b1_user").
		Where("status", 1).
		WhereExists(func(q *db.Query) *db.Query {
			return db.Table(conn, "b1_order").Field("1").
				WhereColumn("b1_order.uid", "=", "b1_user.id").
				Where("amount", ">", 100)
		}).
		Select()
	if err != nil {
		t.Fatalf("B1 真实执行失败: %v", err)
	}
	// status=1 的两个用户里，有金额>100 订单的是 id=1（200）和 id=2（150）
	if len(rows) != 2 {
		t.Fatalf("B1 期望 2 行，实际 %d: %#v", len(rows), rows)
	}
}

// B1：UNION 两臂各有参数 —— 整条语句占位符唯一递增。
func TestB1UnionArmsWithParams(t *testing.T) {
	conn := testdb.Open(t)
	setupB1B2(t)

	a := db.Table(conn, "b1_user").Field("name").Where("status", "=", 1)
	b := db.Table(conn, "b1_user").Field("name").Where("status", "=", 0)
	rows, err := a.Union(b).Select()
	if err != nil {
		t.Fatalf("B1 UNION 真实执行失败: %v", err)
	}
	// 臂一 2 行（status=1）+ 臂二 1 行（status=0），UNION 去重后 3 行
	if len(rows) != 3 {
		t.Fatalf("B1 UNION 期望 3 行，实际 %d: %#v", len(rows), rows)
	}
}

// B2：WhereXor 在真实 PG 上执行——PG 没有语句级 XOR 关键字，
// 修复前生成 `... XOR ...` 直接语法错误（42601）。
func TestB2XorExecutesAgainstPG(t *testing.T) {
	conn := testdb.Open(t)
	setupB1B2(t)

	// id > 1 XOR status = 1：
	//   id=1: 假 XOR 真 = 真 ✓；id=2: 真 XOR 真 = 假 ✗；id=3: 真 XOR 假 = 真 ✓
	rows, err := db.Table(conn, "b1_user").
		Where("id", ">", 1).
		WhereXor("status", "=", 1).
		Order("id").
		Select()
	if err != nil {
		t.Fatalf("B2 XOR 真实执行失败: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("XOR 期望 2 行（id 1 与 3），实际 %d: %#v", len(rows), rows)
	}
	if rows[0]["name"] != "活跃" || rows[1]["name"] != "停用" {
		t.Fatalf("XOR 结果集错误: %#v", rows)
	}
}

// P7 回归：ChunkByID keyset 翻页在真实 PG 上分块正确、不重不漏。
func TestChunkByIDKeyset(t *testing.T) {
	conn := testdb.Open(t)
	setupB1B2(t)

	// b1_user 有 3 行。size=1 强制每块走一次游标翻页。
	var seen []int64
	err := db.Table(conn, "b1_user").ChunkByIDField("id", 1, func(rows []map[string]any) bool {
		for _, r := range rows {
			seen = append(seen, r["id"].(int64))
		}
		return true
	})
	if err != nil {
		t.Fatalf("ChunkByIDField 失败: %v", err)
	}
	if len(seen) != 3 {
		t.Fatalf("应遍历 3 行，实际 %d: %v", len(seen), seen)
	}
	// keyset 保证有序且不重复
	for i := 1; i < len(seen); i++ {
		if seen[i] <= seen[i-1] {
			t.Fatalf("游标翻页应严格递增不重复: %v", seen)
		}
	}
}

// P12 回归：DSN 的 sslmode 参数生效（默认 disable 向后兼容）。
func TestDSNSSLOptions(t *testing.T) {
	if got := pgx.DSN("h", 5432, "db", "u", "p"); !strings.Contains(got, "sslmode=disable") {
		t.Fatalf("缺省应保持 disable: %s", got)
	}
	if got := pgx.DSN("h", 5432, "db", "u", "p", "require"); !strings.Contains(got, "sslmode=require") {
		t.Fatalf("sslmode 参数未生效: %s", got)
	}
}
