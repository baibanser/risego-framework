// Package orm 提供基于结构体标签的模型层。
//
//	type User struct {
//		orm.Base
//		orm.SoftDeletes
//
//		ID        int64     `db:"id" pk:"true"`
//		Name      string    `db:"name"`
//		CreatedAt time.Time `db:"created_at"`
//	}
//
//	u, err := orm.Of[User](conn).Where("id", 1).Find()
//	if u == nil {                       // 未命中返回 (nil, nil)，与 TP 的 find() 一致
//		return nil, rise.Abort(404, "用户不存在")
//	}
//	u.Name = "新名字"
//	err = u.Save()                      // 只更新变化过的列
//
// # 约定优先于配置
//
// 时间戳（CreatedAt / UpdatedAt）、软删除（嵌入 SoftDeletes）、类型转换
// （tag cast）、获取器（GetXxxAttr 方法）都靠约定识别，启动期扫描一次并缓存，
// 运行期只查表不反射。
//
// 表名默认是类型名的 snake_case；不一致时实现 TableNamer 接口覆盖。
//
// # 三处与 ThinkPHP 的差异
//
//   - 读字段不会触发获取器：u.Nickname 是原始值，要 u.Attr("nickname")
//     或 u.ToMap()。Go 不允许拦截字段访问。
//   - 关联不会自动加载：必须先 With("posts") 或用 u.Posts().Get()。
//     好处是 N+1 从「隐蔽的性能问题」变成「编译期看得见的 nil」。
//   - MorphTo 不提供：Go 泛型无法在运行期切换类型，返回 any 比显式
//     BelongsTo 更不安全（见 docs/api-review.md）。
package orm
