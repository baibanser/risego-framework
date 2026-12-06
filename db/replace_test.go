package db_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/db/grammar/mysql"
	"github.com/baibanser/risego-framework/db/mock"
	"github.com/baibanser/risego-framework/internal/testdb"
)

// ── Replace（PG 真库）───────────────────────────────────────────────

func setupReplaceTable(t *testing.T) db.Conn {
	t.Helper()
	conn := testdb.OpenConn(t)
	for _, sql := range []string{
		`DROP TABLE IF EXISTS rp_user`,
		`CREATE TABLE rp_user (
			id     BIGSERIAL PRIMARY KEY,
			name   TEXT,
			status INT NOT NULL DEFAULT 1,
			note   TEXT
		)`,
	} {
		if _, err := conn.Exec(t.Context(), sql); err != nil {
			t.Fatalf("初始化失败 (%s): %v", sql, err)
		}
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(t.Context(), `DROP TABLE IF EXISTS rp_user`)
	})
	return conn
}

func countReplaceRows(t *testing.T, conn db.Conn) int {
	t.Helper()
	v, err := db.Table(conn, "rp_user").Value("count(*)")
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	return int(v.(int64))
}

// Replace 新行直接插入；同主键再 Replace 时更新提供的列，
// 未提供的列保留旧值（PG 语义，与 MySQL REPLACE 的差异写进了文档）。
func TestReplacePGInsertAndUpdate(t *testing.T) {
	conn := setupReplaceTable(t)

	if _, err := db.Table(conn, "rp_user").Replace(map[string]any{
		"name": "张三", "status": 1,
	}, ""); err != nil {
		t.Fatalf("首次 Replace 应插入: %v", err)
	}
	// 无冲突目标的首次 Replace 退化为普通 INSERT（无 RETURNING）
	if n := countReplaceRows(t, conn); n != 1 {
		t.Fatalf("应有 1 行，得到 %d", n)
	}

	v, _ := db.Table(conn, "rp_user").Value("max(id)")
	id := v.(int64)

	// 带主键整体替换
	if _, err := db.Table(conn, "rp_user").Replace(map[string]any{
		"id": id, "name": "张三丰", "status": 2,
	}, "id"); err != nil {
		t.Fatalf("冲突 Replace 应成功: %v", err)
	}
	if n := countReplaceRows(t, conn); n != 1 {
		t.Fatalf("替换后仍应 1 行，得到 %d", n)
	}

	row, err := db.Table(conn, "rp_user").Where("id", id).Find()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if row["name"] != "张三丰" || fmt.Sprint(row["status"]) != "2" {
		t.Fatalf("提供的列应被更新: %v", row)
	}
}

// 未提供的列保留旧值（与 MySQL REPLACE 的关键差异）。
func TestReplacePGPreservesMissingColumns(t *testing.T) {
	conn := setupReplaceTable(t)

	id, _ := db.Table(conn, "rp_user").InsertGetID(map[string]any{
		"name": "李四", "note": "重要备注",
	}, "id")

	// Replace 只提供 name，note 不在 data 里——必须保留
	if _, err := db.Table(conn, "rp_user").Replace(map[string]any{
		"id": id, "name": "李四改",
	}, "id"); err != nil {
		t.Fatalf("Replace 失败: %v", err)
	}

	row, _ := db.Table(conn, "rp_user").Where("id", id).Find()
	if row["note"] != "重要备注" {
		t.Fatalf("未提供的列应保留旧值（PG 语义）: %v", row["note"])
	}
}

// OnConflict 声明的冲突列优先于 pk 参数。
func TestReplacePGUsesDeclaredConflict(t *testing.T) {
	conn := setupReplaceTable(t)

	_, err := db.Table(conn, "rp_user").
		OnConflict("id").
		Replace(map[string]any{"id": 9, "name": "王五"}, "")
	if err != nil {
		t.Fatalf("OnConflict 声明冲突列应生效: %v", err)
	}

	row, _ := db.Table(conn, "rp_user").Where("id", 9).Find()
	if row == nil || row["name"] != "王五" {
		t.Fatalf("应命中 id=9: %v", row)
	}
}

// 无冲突列来源时退化为普通 INSERT（新行本就不冲突）。
func TestReplacePGFallbackPlainInsert(t *testing.T) {
	conn := setupReplaceTable(t)

	if _, err := db.Table(conn, "rp_user").Replace(map[string]any{"name": "赵六"}, ""); err != nil {
		t.Fatalf("无冲突目标应退化为普通插入: %v", err)
	}
	if n := countReplaceRows(t, conn); n != 1 {
		t.Fatalf("应插入 1 行，得到 %d", n)
	}
}

// data 里只有冲突列时退化为 DO NOTHING。
func TestReplacePGConflictOnlyDoNothing(t *testing.T) {
	conn := setupReplaceTable(t)

	id, _ := db.Table(conn, "rp_user").InsertGetID(map[string]any{"name": "孙七"}, "id")

	// 只有主键的 Replace：没有可更新的列，冲突时 DO NOTHING
	if _, err := db.Table(conn, "rp_user").Replace(map[string]any{
		"id": id,
	}, "id"); err != nil {
		t.Fatalf("仅冲突列的 Replace 不应报错: %v", err)
	}
	if n := countReplaceRows(t, conn); n != 1 {
		t.Fatalf("DO NOTHING 不应新增行: %d", n)
	}
}

// ── Replace SQL 形态（MySQL，构造层）────────────────────────────────

// myConn 是带 MySQL 方言声明的测试连接。
type myConn struct{ *mock.Conn }

func (myConn) Grammar() db.Grammar { return mysql.Grammar{} }

// MySQL 方言生成原生 REPLACE INTO。
func TestReplaceMySQLSQLShape(t *testing.T) {
	c := myConn{&mock.Conn{InsertID: 7, Affected: 1}}
	sql, args, err := db.Table(c, "user").ToReplaceSQL(map[string]any{"id": 7, "name": "张三"}, "id")
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if !strings.HasPrefix(sql, "REPLACE INTO") {
		t.Fatalf("MySQL 应生成 REPLACE INTO: %q", sql)
	}
	if !strings.Contains(sql, "`id`, `name`") {
		t.Fatalf("列应反引号引住: %q", sql)
	}
	if len(args) != 2 {
		t.Fatalf("应 2 个参数: %v", args)
	}
}

// PG 形态是翻译后的 upsert。
func TestReplacePGSQLShape(t *testing.T) {
	conn := setupReplaceTable(t)
	sql, _, err := db.Table(conn, "rp_user").
		ToReplaceSQL(map[string]any{"id": 1, "name": "张三"}, "id")
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if !strings.Contains(sql, "ON CONFLICT") || !strings.Contains(sql, "EXCLUDED") {
		t.Fatalf("PG 应翻译成 ON CONFLICT + EXCLUDED: %q", sql)
	}
	if !strings.Contains(sql, "RETURNING") {
		t.Fatalf("带主键应走 RETURNING 取 ID: %q", sql)
	}
}
