package db_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/internal/testdb"
)

// ── 建表 ────────────────────────────────────────────────────────────

func setupCounter(t *testing.T) db.Conn {
	t.Helper()
	conn := testdb.OpenConn(t)

	for _, sql := range []string{
		`DROP TABLE IF EXISTS cf_counter`,
		`CREATE TABLE cf_counter (
			date    TEXT NOT NULL,
			channel TEXT NOT NULL,
			hits    BIGINT NOT NULL DEFAULT 0,
			note    TEXT,
			PRIMARY KEY (date, channel)
		)`,
	} {
		if _, err := conn.Exec(t.Context(), sql); err != nil {
			t.Fatalf("初始化失败 (%s): %v", sql, err)
		}
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(t.Context(), `DROP TABLE IF EXISTS cf_counter`)
	})
	return conn
}

// 冲突时累加：这是统计场景的核心用例。
func TestOnConflictDoUpdateIncrement(t *testing.T) {
	conn := setupCounter(t)

	ins := func() {
		_, err := db.Table(conn, "cf_counter").
			OnConflict("date,channel").
			DoUpdate(map[string]any{"hits": db.Raw(`cf_counter.hits + 1`)}).
			Insert(map[string]any{"date": "2026-12-06", "channel": "web", "hits": 1})
		if err != nil {
			t.Fatalf("插入失败: %v", err)
		}
	}

	ins() // 首次：hits = 1
	ins() // 冲突：hits = 2
	ins() // 冲突：hits = 3

	row, err := db.Table(conn, "cf_counter").Where("date", "2026-12-06").Where("channel", "web").Find()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if got := toInt64(t, row["hits"]); got != 3 {
		t.Fatalf("hits 应为 3，实际 %d", got)
	}

	// 只有一行（没被插成 3 行）
	n, err := db.Table(conn, "cf_counter").Count()
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("应只有 1 行，实际 %d", n)
	}
}

// DO NOTHING 命中冲突时返回 0，且不报错。
func TestOnConflictDoNothing(t *testing.T) {
	conn := setupCounter(t)

	_, err := db.Table(conn, "cf_counter").
		OnConflict("date", "channel").
		Insert(map[string]any{"date": "2026-12-06", "channel": "web", "hits": 5})
	if err != nil {
		t.Fatalf("首次插入失败: %v", err)
	}

	// 第二次同主键 + DoNothing：应返回 0（未插入），且不报错
	id, err := db.Table(conn, "cf_counter").
		OnConflict("date", "channel").
		DoNothing().
		InsertGetID(map[string]any{"date": "2026-12-06", "channel": "web", "hits": 99}, "hits")
	if err != nil {
		t.Fatalf("DoNothing 不应报错: %v", err)
	}
	if id != 0 {
		t.Fatalf("DoNothing 命中冲突应返回 0，实际 %d", id)
	}

	// 原值未被覆盖
	row, _ := db.Table(conn, "cf_counter").Where("date", "2026-12-06").Find()
	if got := toInt64(t, row["hits"]); got != 5 {
		t.Fatalf("原值应保留 5，实际 %d", got)
	}
}

// DO UPDATE 用字面值覆盖。
func TestOnConflictDoUpdateLiteral(t *testing.T) {
	conn := setupCounter(t)

	now := time.Now().Truncate(time.Second)
	for i := 0; i < 2; i++ {
		_, err := db.Table(conn, "cf_counter").
			OnConflict("date,channel").
			DoUpdate(map[string]any{"note": "updated"}).
			Insert(map[string]any{"date": "2026-12-06", "channel": "web", "note": "first"})
		if err != nil {
			t.Fatalf("插入失败: %v", err)
		}
	}
	_ = now

	row, _ := db.Table(conn, "cf_counter").Where("date", "2026-12-06").Find()
	if row["note"] != "updated" {
		t.Fatalf("note 应被覆盖为 updated，实际 %v", row["note"])
	}
}

// DO UPDATE WHERE：条件不满足时不更新。
func TestOnConflictDoUpdateWithWhere(t *testing.T) {
	conn := setupCounter(t)

	// 初始 hits = 10
	_, err := db.Table(conn, "cf_counter").
		Insert(map[string]any{"date": "2026-12-06", "channel": "web", "hits": 10})
	if err != nil {
		t.Fatal(err)
	}

	// 只有 hits < 5 时才累加 —— 不满足，hits 保持 10
	_, err = db.Table(conn, "cf_counter").
		OnConflict("date", "channel").
		DoUpdate(map[string]any{"hits": db.Raw(`cf_counter.hits + 1`)}).
		DoUpdateWhere("hits", "<", 5).
		Insert(map[string]any{"date": "2026-12-06", "channel": "web", "hits": 1})
	if err != nil {
		t.Fatalf("插入失败: %v", err)
	}

	row, _ := db.Table(conn, "cf_counter").Where("date", "2026-12-06").Find()
	if got := toInt64(t, row["hits"]); got != 10 {
		t.Fatalf("条件不满足时不应更新，期望 10，实际 %d", got)
	}

	// 改成 hits > 5：满足，应累加到 11
	_, err = db.Table(conn, "cf_counter").
		OnConflict("date", "channel").
		DoUpdate(map[string]any{"hits": db.Raw(`cf_counter.hits + 1`)}).
		DoUpdateWhere("hits", ">", 5).
		Insert(map[string]any{"date": "2026-12-06", "channel": "web", "hits": 1})
	if err != nil {
		t.Fatalf("插入失败: %v", err)
	}

	row, _ = db.Table(conn, "cf_counter").Where("date", "2026-12-06").Find()
	if got := toInt64(t, row["hits"]); got != 11 {
		t.Fatalf("条件满足时应累加到 11，实际 %d", got)
	}
}

// 批量 upsert。
func TestOnConflictInsertAll(t *testing.T) {
	conn := setupCounter(t)

	rows := []map[string]any{
		{"date": "2026-12-06", "channel": "web", "hits": 1},
		{"date": "2026-12-06", "channel": "app", "hits": 1},
	}
	if _, err := db.Table(conn, "cf_counter").
		OnConflict("date", "channel").
		DoUpdate(map[string]any{"hits": db.Raw(`cf_counter.hits + 1`)}).
		InsertAll(rows); err != nil {
		t.Fatalf("批量插入失败: %v", err)
	}

	// 再来一轮：两条都应累加
	if _, err := db.Table(conn, "cf_counter").
		OnConflict("date", "channel").
		DoUpdate(map[string]any{"hits": db.Raw(`cf_counter.hits + 1`)}).
		InsertAll(rows); err != nil {
		t.Fatalf("批量 upsert 失败: %v", err)
	}

	n, _ := db.Table(conn, "cf_counter").Count()
	if n != 2 {
		t.Fatalf("应只有 2 行，实际 %d", n)
	}

	list, _ := db.Table(conn, "cf_counter").Order("channel").Select()
	for _, r := range list {
		if got := toInt64(t, r["hits"]); got != 2 {
			t.Fatalf("%v 的 hits 应为 2，实际 %d", r["channel"], got)
		}
	}
}

// 列名注入必须在构建期被拒绝。
func TestOnConflictRejectsBadColumn(t *testing.T) {
	conn := setupCounter(t)

	cases := [][]string{
		{"date) ; DROP TABLE cf_counter; --"},
		{"date", "channel FROM x"},
		{""},
	}
	for _, cols := range cases {
		_, err := db.Table(conn, "cf_counter").
			OnConflict(cols...).
			Insert(map[string]any{"date": "x", "channel": "y"})
		if err == nil {
			t.Fatalf("非法列名 %v 应被拒绝", cols)
		}
	}

	// 表还在
	if _, err := db.Table(conn, "cf_counter").Count(); err != nil {
		t.Fatalf("表被破坏了: %v", err)
	}
}

// DoUpdate 的列名同样要校验。
func TestDoUpdateRejectsBadColumn(t *testing.T) {
	conn := setupCounter(t)

	_, err := db.Table(conn, "cf_counter").
		OnConflict("date").
		DoUpdate(map[string]any{"hits = 1; DROP TABLE cf_counter; --": 1}).
		Insert(map[string]any{"date": "x", "channel": "y"})
	if err == nil {
		t.Fatal("非法更新列名应被拒绝")
	}
}

// 生成的 SQL 结构正确（冲突子句在 RETURNING 之前）。
func TestOnConflictSQLOrder(t *testing.T) {
	conn := setupCounter(t)

	sql, _ := db.Table(conn, "cf_counter").
		OnConflict("date", "channel").
		DoUpdate(map[string]any{"hits": db.Raw(`cf_counter.hits + 1`)}).
		ToInsertSQL(map[string]any{"date": "d", "channel": "c", "hits": 1})

	onIdx := strings.Index(sql, "ON CONFLICT")
	retIdx := strings.Index(sql, "RETURNING")
	if onIdx < 0 {
		t.Fatalf("SQL 缺少 ON CONFLICT: %s", sql)
	}
	if retIdx >= 0 && onIdx > retIdx {
		t.Fatalf("ON CONFLICT 必须在 RETURNING 之前: %s", sql)
	}
}

// toInt64 把查询结果转成 int64（PG 的 bigint 可能是 int64 或 []byte）。
func toInt64(t *testing.T, v any) int64 {
	t.Helper()
	switch x := v.(type) {
	case int64:
		return x
	case int32:
		return int64(x)
	case int:
		return int64(x)
	case []byte:
		var n int64
		if _, err := fmt.Sscan(string(x), &n); err != nil {
			t.Fatalf("转 int64 失败: %v (%q)", err, x)
		}
		return n
	case string:
		var n int64
		if _, err := fmt.Sscan(x, &n); err != nil {
			t.Fatalf("转 int64 失败: %v (%q)", err, x)
		}
		return n
	}
	t.Fatalf("无法转成 int64: %T %v", v, v)
	return 0
}
