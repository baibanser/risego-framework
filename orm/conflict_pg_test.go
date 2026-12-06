package orm_test

import (
	"testing"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/internal/testdb"
	"github.com/baibanser/risego-framework/orm"
)

// OrmCounter 演示 ORM 层的 upsert。
type OrmCounter struct {
	orm.Base
	Date    string `db:"date" pk:"true"`
	Channel string `db:"channel" pk:"true"`
	Hits    int64  `db:"hits"`
}

func setupOrmCounter(t *testing.T) db.Conn {
	t.Helper()
	conn := testdb.OpenConn(t)

	for _, sql := range []string{
		`DROP TABLE IF EXISTS orm_counter`,
		`CREATE TABLE orm_counter (
			date    TEXT NOT NULL,
			channel TEXT NOT NULL,
			hits    BIGINT NOT NULL DEFAULT 0,
			PRIMARY KEY (date, channel)
		)`,
	} {
		if _, err := conn.Exec(t.Context(), sql); err != nil {
			t.Fatalf("初始化失败: %v", err)
		}
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(t.Context(), `DROP TABLE IF EXISTS orm_counter`)
	})
	return conn
}

// ORM 层的 OnConflict 透传可用，且累加语义正确。
func TestOrmOnConflictIncrement(t *testing.T) {
	conn := setupOrmCounter(t)

	for i := 0; i < 3; i++ {
		_, err := orm.Of[OrmCounter](conn).
			OnConflict("date", "channel").
			DoUpdate(map[string]any{"hits": db.Raw(`orm_counter.hits + 1`)}).
			InsertMap(map[string]any{"date": "2026-12-06", "channel": "web", "hits": 1})
		if err != nil {
			t.Fatalf("第 %d 次 upsert 失败: %v", i+1, err)
		}
	}

	row, err := orm.Of[OrmCounter](conn).
		Where("date", "2026-12-06").
		Where("channel", "web").
		Find()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if row == nil {
		t.Fatal("应查到记录")
	}
	if row.Hits != 3 {
		t.Fatalf("hits 应为 3，实际 %d", row.Hits)
	}
}

// ORM 层 Count 确认只有一行。
func TestOrmOnConflictSingleRow(t *testing.T) {
	conn := setupOrmCounter(t)

	for i := 0; i < 5; i++ {
		_, _ = orm.Of[OrmCounter](conn).
			OnConflict("date", "channel").
			DoNothing().
			InsertMap(map[string]any{"date": "2026-12-06", "channel": "web", "hits": 1})
	}

	n, err := orm.Of[OrmCounter](conn).Count()
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("DoNothing 应只留 1 行，实际 %d", n)
	}
}
