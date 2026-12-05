package mysql_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/db/grammar/mysql"
	"github.com/baibanser/risego-framework/db/mock"
)

// conn 是带方言声明的测试连接。
type conn struct{ *mock.Conn }

func (conn) Grammar() db.Grammar { return mysql.Grammar{} }

func newConn() conn {
	return conn{&mock.Conn{InsertID: 7, Affected: 1}}
}

func TestSelectSQL(t *testing.T) {
	c := newConn()
	sql, args := db.Table(c, "user").
		Where("id", 1).
		Where("age", ">", 18).
		Limit(10, 20).
		ToSQL()

	want := "SELECT * FROM `user` WHERE `id` = ? AND `age` > ? LIMIT 20, 10"
	if sql != want {
		t.Fatalf("MySQL SQL 不符\nwant: %s\n got: %s", want, sql)
	}
	if len(args) != 2 || args[0] != 1 || args[1] != 18 {
		t.Fatalf("参数不符: %v", args)
	}
}

func TestInsertWithoutReturning(t *testing.T) {
	c := newConn()

	id, err := db.Table(c, "user").InsertGetID(map[string]any{"name": "a"}, "id")
	if err != nil {
		t.Fatal(err)
	}
	if id != 7 {
		t.Fatalf("应使用 LastInsertID 得到 7，实际 %d", id)
	}

	got := c.LastSQL()
	if strings.Contains(got, "RETURNING") {
		t.Fatalf("MySQL 不应生成 RETURNING: %s", got)
	}
	if want := "INSERT INTO `user` (`name`) VALUES (?)"; got != want {
		t.Fatalf("INSERT SQL 不符\nwant: %s\n got: %s", want, got)
	}
}

func TestTimeRange(t *testing.T) {
	c := newConn()
	sql, _ := db.Table(c, "log").WhereTime("created_at", "today").ToSQL()

	if !strings.Contains(sql, "CURDATE()") {
		t.Fatalf("应使用 CURDATE: %s", sql)
	}
	if strings.Contains(sql, "date_trunc") {
		t.Fatalf("不应出现 PG 函数: %s", sql)
	}
}

func TestQuoteIdent(t *testing.T) {
	cases := map[string]string{
		"user":        "`user`",
		"user.name":   "`user`.`name`",
		"name as n":   "`name` AS `n`",
		"COUNT(*)":    "COUNT(*)",
		"data->>name": "data->>name",
		"*":           "*",
		"weird`name":  "`weird``name`",
	}
	for in, want := range cases {
		if got := (mysql.Grammar{}).QuoteIdent(in); got != want {
			t.Fatalf("QuoteIdent(%q) want %q got %q", in, want, got)
		}
	}
}

// 同一份构造器代码换方言产出不同 SQL——这是抽象真的存在的证据。
func TestSameBuilderDifferentGrammar(t *testing.T) {
	pgConn := &mock.Conn{}
	myConn := newConn()

	build := func(c db.Conn) string {
		s, _ := db.Table(c, "user").Where("id", 1).Order("id desc").Limit(5).ToSQL()
		return s
	}

	pg := build(pgConn)
	my := build(myConn)

	if pg == my {
		t.Fatalf("两种方言生成了相同 SQL，说明方言层没有真正生效: %s", pg)
	}
	if !strings.Contains(pg, `"user"`) || !strings.Contains(pg, "$1") {
		t.Fatalf("PG SQL 不符: %s", pg)
	}
	if !strings.Contains(my, "`user`") || !strings.Contains(my, "?") {
		t.Fatalf("MySQL SQL 不符: %s", my)
	}
}
