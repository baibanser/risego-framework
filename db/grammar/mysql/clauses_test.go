package mysql_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/db/grammar/mysql"
	"github.com/baibanser/risego-framework/db/mock"
)

type myConn struct{ mock.Conn }

func (c *myConn) Grammar() db.Grammar { return mysql.Grammar{} }

// MySQL 方言必须能把新语法（JOIN/GROUP/HAVING/聚合）渲染成 MySQL 形式：
// 反引号引用、? 占位、LIMIT offset, count。
func TestMySQLAdvancedClauses(t *testing.T) {
	conn := &myConn{}
	sql, args := db.Table(conn, "user").Alias("u").
		Field("u.id", "COUNT(*) as cnt").
		LeftJoin("role r", "`u`.`role_id` = `r`.`id`").
		Where("u.status", 1).
		Group("u.id").
		Having("COUNT(*)", ">", 2).
		Order("cnt desc").
		Page(2, 10).
		ToSQL()

	want := "SELECT `u`.`id`, COUNT(*) AS `cnt` FROM `user` AS `u` " +
		"LEFT JOIN `role` AS `r` ON `u`.`role_id` = `r`.`id` " +
		"WHERE `u`.`status` = ? GROUP BY `u`.`id` HAVING COUNT(*) > ? " +
		"ORDER BY `cnt` DESC LIMIT 10, 10"

	if sql != want {
		t.Fatalf("SQL 不符合预期\n want: %s\n  got: %s", want, sql)
	}
	if len(args) != 2 || args[0] != 1 || args[1] != 2 {
		t.Fatalf("args 不符合预期: %v", args)
	}
}

// MySQL 里纯数字字段表达式（子查询 SELECT 1）不能加反引号。
func TestMySQLNumericLiteral(t *testing.T) {
	conn := &myConn{}
	sub := db.Table(conn, "order").Field("1").WhereColumn("order.uid", "=", "user.id")
	sql, _ := db.Table(conn, "user").Where("id", sub).ToSQL()

	if !strings.Contains(sql, "SELECT 1 FROM") {
		t.Fatalf("数字字面量被错误引用: %s", sql)
	}
	if strings.Contains(sql, "`1`") {
		t.Fatalf("数字字面量不应加反引号: %s", sql)
	}
}
