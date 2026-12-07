package db_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/db/mock"
)

// B1 回归：占位符必须跨 EXISTS 子查询、UNION 各臂、Raw 条件统一编号。
// 此前各子构造器独立从 $1 计数，外层带参数时占位符冲突、参数错绑
// （真实 PG 上报 "expected N arguments, got M"）。契约测试之外，
// db/pgx 集成测试有对真实库的执行用例兜底。
func TestPlaceholderNumberingAcrossSubqueries(t *testing.T) {
	conn := &mock.Conn{}

	t.Run("外层参数 + EXISTS 子查询参数", func(t *testing.T) {
		sql, args := db.Table(conn, "user").
			Where("status", 1).
			WhereExists(func(q *db.Query) *db.Query {
				return db.Table(conn, "order").Field("1").
					WhereColumn("order.uid", "=", "user.id").
					Where("amount", ">", 100)
			}).
			ToSQL()
		want := `SELECT * FROM "user" WHERE "status" = $1 AND EXISTS (SELECT 1 FROM "order" WHERE "order"."uid" = "user"."id" AND "amount" > $2)`
		if sql != want {
			t.Fatalf("SQL 占位符未续接：\n got: %s\nwant: %s", sql, want)
		}
		if len(args) != 2 || args[0] != 1 || args[1] != 100 {
			t.Fatalf("参数错位: %v", args)
		}
	})

	t.Run("外层参数 + UNION 两臂各有参数", func(t *testing.T) {
		a := db.Table(conn, "t1").Field("id").Where("x", ">", 1)
		b := db.Table(conn, "t2").Field("id").Where("y", "<", 2)
		c := db.Table(conn, "t3").Field("id").Where("z", "=", 3)
		sql, args := a.Union(b).UnionAll(c).ToSQL()

		for _, want := range []string{"$1", "$2", "$3"} {
			if !strings.Contains(sql, want) {
				t.Fatalf("SQL 缺少占位符 %s: %s", want, sql)
			}
		}
		if strings.Contains(sql, "$4") {
			t.Fatalf("占位符越界: %s", sql)
		}
		if len(args) != 3 {
			t.Fatalf("应有 3 个参数, got %v", args)
		}
	})

	t.Run("Raw 条件的 $N 在外层有参数时重编号", func(t *testing.T) {
		sql, args := db.Table(conn, "user").
			Where("status", 1).
			WhereRaw("score > $1 AND score < $2", 10, 20).
			Where("id", ">", 5).
			ToSQL()
		want := `SELECT * FROM "user" WHERE "status" = $1 AND score > $2 AND score < $3 AND "id" > $4`
		if sql != want {
			t.Fatalf("Raw 占位符未重编号：\n got: %s\nwant: %s", sql, want)
		}
		if len(args) != 4 {
			t.Fatalf("应有 4 个参数, got %v", args)
		}
	})

	t.Run("分组后再接 EXISTS 续接（KindGroup 显式传递 end）", func(t *testing.T) {
		sql, args := db.Table(conn, "user").
			Where("status", 1).
			WhereGroup(func(g *db.Cond) {
				g.Where("age", ">", 18).WhereOr("level", "<", 3)
			}).
			WhereExists(func(q *db.Query) *db.Query {
				return db.Table(conn, "order").Field("1").Where("amount", ">", 100)
			}).
			ToSQL()
		if !strings.Contains(sql, `"amount" > $4`) {
			t.Fatalf("分组后 EXISTS 占位符未续接: %s", sql)
		}
		if len(args) != 4 {
			t.Fatalf("应有 4 个参数, got %v", args)
		}
	})
}

// B3 回归：条件丢失必须走 buildErr 通道，绝不静默。
func TestSilentConditionDrop(t *testing.T) {
	conn := &mock.Conn{}

	t.Run("WhereGroup 内操作符拼错 → 执行时报错", func(t *testing.T) {
		q := db.Table(conn, "user").WhereGroup(func(g *db.Cond) {
			g.Where("tenant_id", "=", "t1").Where("age", "bogus_op", 1)
		})
		_, args := q.ToSQL()
		if len(args) != 0 {
			t.Fatalf("构造失败的分组不应产出条件, got args %v", args)
		}
		if _, err := q.Select(); err == nil {
			t.Fatal("构造失败的分组应在执行时抛错，而不是静默查询")
		}
	})

	t.Run("WhereExists 回调返回 nil → 执行时报错", func(t *testing.T) {
		q := db.Table(conn, "user").WhereExists(func(q *db.Query) *db.Query { return nil })
		if _, err := q.Select(); err == nil {
			t.Fatal("WhereExists 返回 nil 应报错，而不是静默丢条件")
		}
	})

	t.Run("WhereTime 规则拼错 → 执行时报错", func(t *testing.T) {
		q := db.Table(conn, "user").WhereTime("created_at", "todya")
		if _, err := q.Select(); err == nil {
			t.Fatal("WhereTime 未知规则应报错，而不是静默不过滤")
		}
	})

	// X2 回归：Where(func(*Cond)) 直传闭包路径同样不能静默吞错。
	t.Run("Where 闭包内解析失败 → 执行时报错", func(t *testing.T) {
		q := db.Table(conn, "user").Where(func(g *db.Cond) {
			g.Where("tenant_id", "bogus_op", 1)
		})
		if _, err := q.Select(); err == nil {
			t.Fatal("Where 闭包内条件解析失败应报错，而不是静默丢条件")
		}
	})

	// X4 回归：EXISTS 子查询构建失败必须向上抛错。此前静默降级为
	// "1 = 0"，对 NOT EXISTS 是恒真（fail-open）——条件失效被伪装成
	// 「查询全部通过」，比丢条件更隐蔽。
	t.Run("NOT EXISTS 子查询构建失败 → 执行时报错", func(t *testing.T) {
		q := db.Table(conn, "user").WhereNotExists(func(sub *db.Query) *db.Query {
			return sub.Table("order").Where("uid", "bogus_op", 1)
		})
		if _, err := q.Select(); err == nil {
			t.Fatal("NOT EXISTS 子查询构建失败应报错，而不是降级为恒真")
		}
	})

	t.Run("EXISTS 子查询构建失败 → 执行时报错", func(t *testing.T) {
		q := db.Table(conn, "user").WhereExists(func(sub *db.Query) *db.Query {
			return sub.Table("order").Where("uid", "bogus_op", 1)
		})
		if _, err := q.Select(); err == nil {
			t.Fatal("EXISTS 子查询构建失败应报错，而不是静默降级为恒假")
		}
	})
}

// B2 回归：XOR 展开的布尔等价性与左结合。
func TestXorExpansion(t *testing.T) {
	conn := &mock.Conn{}

	t.Run("三元素左结合", func(t *testing.T) {
		sql, args := db.Table(conn, "user").
			Where("a", 1).WhereXor("b", 2).WhereXor("c", 3).
			ToSQL()
		if strings.Contains(strings.ToUpper(sql), " XOR ") {
			t.Fatalf("不应生成 XOR 关键字: %s", sql)
		}
		// 占位符按编号绑定：展开复用 $1..$3，不新增参数
		if len(args) != 3 {
			t.Fatalf("XOR 展开不应新增参数, got %v", args)
		}
		if !strings.Contains(sql, "AND NOT") || !strings.Contains(sql, "OR") {
			t.Fatalf("未展开为布尔等价式: %s", sql)
		}
		// 左结合：(a XOR b) XOR c —— 第二次展开的前文必须是整体括住的
		// 第一个展开式，而非其某个 OR 臂。
		want := `SELECT * FROM "user" WHERE (( ( (( ( "a" = $1 ) AND NOT ( "b" = $2 )) OR (( NOT ( "a" = $1 )) AND ( "b" = $2 ))) ) AND NOT ( "c" = $3 )) OR (( NOT ( (( ( "a" = $1 ) AND NOT ( "b" = $2 )) OR (( NOT ( "a" = $1 )) AND ( "b" = $2 ))) )) AND ( "c" = $3 )))`
		if sql != want {
			t.Fatalf("三元素左结合展开错误：\n got: %s\nwant: %s", sql, want)
		}
	})

	// X1 回归：XOR 展开式的顶层 OR 必须整体括住，
	// 否则后续 AND 会因优先级只结合到第二个 OR 臂。
	t.Run("XOR 展开式后接 AND（优先级保护）", func(t *testing.T) {
		sql, args := db.Table(conn, "user").
			Where("a", 1).WhereXor("b", 2).Where("c", 3).
			ToSQL()
		want := `SELECT * FROM "user" WHERE (( ( "a" = $1 ) AND NOT ( "b" = $2 )) OR (( NOT ( "a" = $1 )) AND ( "b" = $2 ))) AND "c" = $3`
		if sql != want {
			t.Fatalf("XOR 展开式未整体括住，AND 语义错误：\n got: %s\nwant: %s", sql, want)
		}
		if len(args) != 3 {
			t.Fatalf("参数数量错误, got %v", args)
		}
	})

	t.Run("分组内 XOR", func(t *testing.T) {
		sql, _ := db.Table(conn, "user").WhereGroup(func(g *db.Cond) {
			g.Where("a", 1).WhereXor("b", 2)
		}).ToSQL()
		if strings.Contains(strings.ToUpper(sql), " XOR ") {
			t.Fatalf("分组内不应生成 XOR 关键字: %s", sql)
		}
		if !strings.HasPrefix(sql, `SELECT * FROM "user" WHERE ((( ( "a"`) {
			t.Fatalf("分组括号丢失: %s", sql)
		}
	})
}

// P9 回归：单字符串多列排序（TP 迁移用户的本能写法）。
func TestOrderMultiColumnString(t *testing.T) {
	conn := &mock.Conn{}

	sql, _ := db.Table(conn, "user").
		Where("status", 1).
		Order("id desc, name asc, length(name) desc").
		ToSQL()
	want := `SELECT * FROM "user" WHERE "status" = $1 ORDER BY "id" DESC, "name" ASC, length(name) DESC`
	if sql != want {
		t.Fatalf("多列排序渲染错误：\n got: %s\nwant: %s", sql, want)
	}
}

// Nit4 回归：Value(field) 在已设 Field 集合不含该字段时以 field 为准。
func TestValueOverridesFields(t *testing.T) {
	conn := &mock.Conn{Columns: []string{"email"}, Data: [][]any{{"a@b.c"}}}

	v, err := db.Table(conn, "user").Field("name").Value("email")
	if err != nil {
		t.Fatal(err)
	}
	if v != "a@b.c" {
		t.Fatalf("Value 应返回指名字段 email 的值，实际 %v", v)
	}
	// 实际执行的 SQL 查的是 email，而不是已设的 name
	if len(conn.Queries) == 0 || !strings.Contains(conn.Queries[0][0].(string), `"email"`) {
		t.Fatalf("Value 应以指名字段查询: %#v", conn.Queries)
	}
}
