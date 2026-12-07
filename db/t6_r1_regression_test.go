package db_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/db/mock"
)

// T6-R1：OnConflict 重复声明自动去重。
// 此前 Replace 等内部路径在已有声明之上再追加，生成
// ON CONFLICT ("a", "b", "a", "b") 这类重复目标。
func TestOnConflictDedupColumns(t *testing.T) {
	q := db.Table(&mock.Conn{}, "counter").OnConflict("date", "channel")
	sql, _, err := q.ToReplaceSQL(map[string]any{"date": "d", "channel": "c", "hits": 1}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sql, `ON CONFLICT ("date", "channel") DO UPDATE`) {
		t.Fatalf("冲突列应去重: %s", sql)
	}
	if strings.Count(sql, `"date"`) != 2 { // 目标列 1 次 + INSERT 列清单 1 次
		t.Fatalf("目标列不应重复出现: %s", sql)
	}

	// 直接连续声明同样去重
	q2 := db.Table(&mock.Conn{}, "counter").OnConflict("a").OnConflict("a").OnConflict("b")
	sql2, _ := q2.ToInsertSQL(map[string]any{"a": 1})
	if !strings.Contains(sql2, `ON CONFLICT ("a", "b")`) {
		t.Fatalf("连续声明应去重: %s", sql2)
	}
}

// T6-R1：DoUpdateWhere 的 op 必须走值比较白名单。
// 此前任意字符串直拼进 SQL（拼接面无兜底），非法操作符现在记入
// buildErr 执行时抛出。
func TestDoUpdateWhereOpWhitelist(t *testing.T) {
	bad := db.Table(&mock.Conn{}, "counter").
		OnConflict("id").
		DoUpdate(map[string]any{"hits": db.Raw("counter.hits + 1")}).
		DoUpdateWhere("hits", "= 0; DROP TABLE x; --", 1)
	if err := bad.Err(); err == nil {
		t.Fatal("非法操作符应记入 buildErr")
	}

	good := db.Table(&mock.Conn{}, "counter").
		OnConflict("id").
		DoUpdate(map[string]any{"hits": db.Raw("counter.hits + 1")}).
		DoUpdateWhere("hits", "<", 100)
	sql, args := good.ToInsertSQL(map[string]any{"id": 1, "hits": 1})
	if !strings.Contains(sql, `WHERE "counter"."hits" < $3`) {
		t.Fatalf("合法操作符应正常渲染: %s", sql)
	}
	if len(args) != 3 {
		t.Fatalf("参数数应为 3，实际 %d", len(args))
	}

	// IN/BETWEEN/NULL 与单值签名不符，同样拒绝
	for _, op := range []string{"in", "between", "null", "notnull"} {
		q := db.Table(&mock.Conn{}, "c").OnConflict("id").DoUpdateWhere("v", op, 1)
		if q.Err() == nil {
			t.Fatalf("操作符 %q 应被拒绝", op)
		}
	}
}

// T6-R1：Update/Delete/incDec/InsertAll 未设置表名时给明确错误，
// 而不是生成 "UPDATE  SET" 让数据库报难懂的语法错。
func TestWriteWithoutTable(t *testing.T) {
	conn := &mock.Conn{}

	if _, err := db.New(conn).Update(map[string]any{"a": 1}); err == nil || !strings.Contains(err.Error(), "table not set") {
		t.Fatalf("Update 缺表名应有明确错误: %v", err)
	}
	if _, err := db.New(conn).Delete(); err == nil || !strings.Contains(err.Error(), "table not set") {
		t.Fatalf("Delete 缺表名应有明确错误: %v", err)
	}
	if _, err := db.New(conn).SetInc("hits"); err == nil || !strings.Contains(err.Error(), "table not set") {
		t.Fatalf("SetInc 缺表名应有明确错误: %v", err)
	}
	if _, err := db.New(conn).InsertAll([]map[string]any{{"a": 1}}); err == nil || !strings.Contains(err.Error(), "table not set") {
		t.Fatalf("InsertAll 缺表名应有明确错误: %v", err)
	}
}
