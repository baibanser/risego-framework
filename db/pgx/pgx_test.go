package pgx_test

import (
	"context"
	"errors"
	"testing"

	"github.com/baibanser/risego-framework/db/pgx"
	"github.com/baibanser/risego-framework/internal/testdb"
)

func TestConnectAndQuery(t *testing.T) {
	conn := testdb.Open(t)
	ctx := context.Background()

	rows, err := conn.Query(ctx, `SELECT 1 AS "a", 'hello' AS "b"`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	if cols := rows.Columns(); len(cols) != 2 || cols[0] != "a" || cols[1] != "b" {
		t.Fatalf("列名不符: %v", cols)
	}

	if !rows.Next() {
		t.Fatal("没有返回行")
	}
	var a int
	var b string
	if err := rows.Scan(&a, &b); err != nil {
		t.Fatal(err)
	}
	if a != 1 || b != "hello" {
		t.Fatalf("扫描结果不符: %d %q", a, b)
	}
}

// RETURNING 是 PostgreSQL 取代 LastInsertID 的方式，必须先验证。
func TestInsertReturning(t *testing.T) {
	conn := testdb.Open(t)
	ctx := context.Background()

	table := setupTable(t, conn, "t_returning")
	defer dropTable(t, conn, table)

	rows, err := conn.Query(ctx,
		`INSERT INTO "`+table+`" ("name") VALUES ($1) RETURNING "id"`, "abc")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	if !rows.Next() {
		t.Fatal("RETURNING 没有返回行")
	}
	var id int64
	if err := rows.Scan(&id); err != nil {
		t.Fatal(err)
	}
	if id <= 0 {
		t.Fatalf("自增 ID 异常: %d", id)
	}
}

func TestExecRowsAffected(t *testing.T) {
	conn := testdb.Open(t)
	ctx := context.Background()

	table := setupTable(t, conn, "t_exec")
	defer dropTable(t, conn, table)

	if _, err := conn.Exec(ctx, `INSERT INTO "`+table+`" ("name") VALUES ($1), ($2)`, "a", "b"); err != nil {
		t.Fatal(err)
	}

	res, err := conn.Exec(ctx, `UPDATE "`+table+`" SET "name" = $1`, "z")
	if err != nil {
		t.Fatal(err)
	}
	if n := res.RowsAffected(); n != 2 {
		t.Fatalf("影响行数 want 2 got %d", n)
	}

	// PostgreSQL 不支持 LastInsertID，应返回明确错误
	if _, err := res.LastInsertID(); !errors.Is(err, pgx.ErrNoLastInsertID) {
		t.Fatalf("期望 ErrNoLastInsertID，实际 %v", err)
	}
}

func TestTransactionCommit(t *testing.T) {
	conn := testdb.Open(t)
	ctx := context.Background()

	table := setupTable(t, conn, "t_commit")
	defer dropTable(t, conn, table)

	err := conn.Transaction(ctx, func(tx *pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO "`+table+`" ("name") VALUES ($1)`, "committed")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	var n int
	row, err := conn.Query(ctx, `SELECT count(*) FROM "`+table+`"`)
	if err != nil {
		t.Fatal(err)
	}
	defer row.Close()
	row.Next()
	if err := row.Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("提交后应有 1 行，实际 %d", n)
	}
}

func TestTransactionRollback(t *testing.T) {
	conn := testdb.Open(t)
	ctx := context.Background()

	table := setupTable(t, conn, "t_rollback")
	defer dropTable(t, conn, table)

	sentinel := errors.New("boom")
	err := conn.Transaction(ctx, func(tx *pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO "`+table+`" ("name") VALUES ($1)`, "discarded"); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("应原样返回业务错误，实际 %v", err)
	}

	var n int
	row, _ := conn.Query(ctx, `SELECT count(*) FROM "`+table+`"`)
	defer row.Close()
	row.Next()
	_ = row.Scan(&n)
	if n != 0 {
		t.Fatalf("回滚后应为 0 行，实际 %d", n)
	}
}

// 嵌套事务走 SAVEPOINT：内层失败不应影响外层。
func TestNestedTransaction(t *testing.T) {
	conn := testdb.Open(t)
	ctx := context.Background()

	table := setupTable(t, conn, "t_nested")
	defer dropTable(t, conn, table)

	err := conn.Transaction(ctx, func(tx *pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO "`+table+`" ("name") VALUES ($1)`, "outer"); err != nil {
			return err
		}

		// 内层失败，仅回滚到 savepoint
		_ = tx.Transaction(ctx, func(inner *pgx.Tx) error {
			if _, err := inner.Exec(ctx, `INSERT INTO "`+table+`" ("name") VALUES ($1)`, "inner"); err != nil {
				return err
			}
			return errors.New("inner failed")
		})

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	var n int
	row, _ := conn.Query(ctx, `SELECT count(*) FROM "`+table+`"`)
	defer row.Close()
	row.Next()
	_ = row.Scan(&n)
	if n != 1 {
		t.Fatalf("只应保留外层插入，实际 %d 行", n)
	}
}

// ── 测试辅助 ────────────────────────────────────────────────────────

func setupTable(t *testing.T, conn *pgx.Conn, name string) string {
	t.Helper()
	ctx := context.Background()

	table := name // 每个测试用独立表，避免相互干扰
	if _, err := conn.Exec(ctx, `DROP TABLE IF EXISTS "`+table+`"`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `CREATE TABLE "`+table+`" (
		"id"   bigserial PRIMARY KEY,
		"name" text NOT NULL DEFAULT ''
	)`); err != nil {
		t.Fatal(err)
	}
	return table
}

func dropTable(t *testing.T, conn *pgx.Conn, table string) {
	t.Helper()
	if _, err := conn.Exec(context.Background(), `DROP TABLE IF EXISTS "`+table+`"`); err != nil {
		t.Logf("清理表 %s 失败: %v", table, err)
	}
}
