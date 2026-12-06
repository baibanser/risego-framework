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
package db
