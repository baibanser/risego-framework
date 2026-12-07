// Package db 提供链式查询构造器与方言抽象。
//
//	q := db.Table(conn, "user").Where("status", 1).Order("id desc").Limit(10)
//	rows, err := q.Select()          // []map[string]any
//
// # 职责边界
//
// 构造器只决定「结构」：查哪些字段、什么条件、怎么排序、取多少行。
// 具体的标识符引用（"user" 还是 `user`）、占位符（$1 还是 ?）、分页写法、
// 时间函数、取主键的方式，全部交给 Grammar（方言）。
//
// 所以换数据库只需换驱动，构造器代码一行不用改：
//
//	PostgreSQL  SELECT * FROM "user" WHERE "status" = $1 LIMIT 10
//	MySQL       SELECT * FROM `user` WHERE `status` = ? LIMIT 10
//
// # 写时复制
//
// 每次链式调用返回新查询，不修改原对象。这样并发安全，也不会出现
// 「复用一个基础查询，结果越拼越长」的问题。代价是每步约 64B 分配。
//
// 需要共享基础条件时显式封装：
//
//	base := func() *db.Query { return db.Table(conn, "post").Where("status", 1) }
//	a, _ := base().Where("type", "news").Select()
//	b, _ := base().Where("type", "blog").Select()
//
// # 标识符与值：两条互不相通的通道
//
// 值参数（Where 的比较值、Insert 的值、Update 的 set 值）全部走占位符绑定，
// 不存在字符串拼接。但表名、字段名、排序、分组属于「标识符通道」——它们会被
// 直接拼进 SQL，因此框架把它们当作**可信输入**：
//
//	q.Table(conn, "user").Order("id desc")   // 可信：写死的标识符
//	q.Order(r.URL.Query().Get("sort"))       // 危险：用户可控
//
// QuoteIdent 会给普通标识符加引号，但含 "(" 或 "->" 的表达式为了支持
// COUNT(*)、json->>'k' 这类写法是原样透传的，这条通道不做语义检查。
// 任何来自请求的数据进入标识符位置前，必须先映射白名单：
//
//	allowed := map[string]string{
//		"time": "created_at",
//		"hot":  "views desc",
//	}
//	if col, ok := allowed[r.URL.Query().Get("sort")]; ok {
//		q.Order(col)
//	}
//
// 或直接用 OrderSafe：它只接受 [A-Za-z0-9_.] 形态的字段名与 asc/desc，
// 校验失败走 buildErr，执行时抛出而不是静默忽略。
//
// 字段对字段比较（WhereColumn）的操作符是第三条通道，走白名单：只接受
// 基础比较符、LIKE 族与定点枚举的操作符（PG 的 @>/<@/&&/~ 族/@@/%/OVERLAPS/
// IS [NOT] DISTINCT FROM、MySQL 的 <=> 等，完整清单见 where.go 的
// columnOpAlias）；无法枚举的操作符（extensions、~~ 等）请显式走
// WhereColumnRaw 逃生口——同样是可信输入，严禁来自用户数据。
package db
