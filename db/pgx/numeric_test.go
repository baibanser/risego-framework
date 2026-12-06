package pgx_test

import (
	"context"
	"testing"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/internal/testdb"
)

// NUMERIC 默认会被 pgx 扫成 pgtype.Numeric，上层（orm 的 toFloat64、模板）
// 认不出来，表现为价格显示 0 且不报错。驱动层必须归一化成 float64。
func TestNumericNormalized(t *testing.T) {
	conn := testdb.Open(t)
	ctx := context.Background()

	if _, err := conn.Exec(ctx, `
		DROP TABLE IF EXISTS numerictest;
		CREATE TABLE numerictest (
			id    BIGSERIAL PRIMARY KEY,
			price NUMERIC(10,2) NOT NULL,
			ratio NUMERIC,
			note  TEXT
		);
		INSERT INTO numerictest (price, ratio, note) VALUES (1299.00, 0.25, 'x'), (19.90, NULL, 'y');
	`); err != nil {
		t.Fatal(err)
	}

	rows, err := db.Table(conn, "numerictest").Order("id").Select()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("行数不符: %d", len(rows))
	}

	price, ok := rows[0]["price"].(float64)
	if !ok {
		t.Fatalf("NUMERIC 应归一化为 float64，实际 %T", rows[0]["price"])
	}
	if price != 1299.00 {
		t.Fatalf("price = %v", price)
	}

	if ratio, ok := rows[0]["ratio"].(float64); !ok || ratio != 0.25 {
		t.Fatalf("ratio = %v (%T)", rows[0]["ratio"], rows[0]["ratio"])
	}

	// NULL 的 NUMERIC 应是 nil，而不是 0
	if rows[1]["ratio"] != nil {
		t.Fatalf("NULL 应为 nil，实际 %#v", rows[1]["ratio"])
	}

	// 字符串列不受影响
	if rows[0]["note"] != "x" {
		t.Fatalf("note = %v", rows[0]["note"])
	}
}
