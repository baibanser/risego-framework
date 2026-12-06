# 2. 数据与关联

> 目标：知道什么时候用构造器、什么时候用模型，以及关联怎么不踩 N+1。

## 2.1 模型长什么样

```go
type Product struct {
	orm.Base

	ID        int64     `db:"id" pk:"true"`
	Name      string    `db:"name"`
	Price     float64   `db:"price"`
	Stock     int       `db:"stock"`
	CreatedAt time.Time `db:"created_at"`
}
```

`orm.Base` 提供 `Save / Delete / Attr / ToMap / Hidden / Relation` 等方法。它本身没有字段，所以嵌入不会污染你的结构体。

**表名默认是类型名的 snake_case**：`Product` → `product`。不一致时显式声明：

```go
func (Order) TableName() string { return "shop_order" }
```

示例里 `Order` 必须声明，因为 `order` 是 SQL 保留字。虽然框架会给标识符加引号，但让表名本身避开保留字更省心。

**时间戳靠字段名识别**：`CreatedAt` / `UpdatedAt` 是 `time.Time` 就自动填充，不需要额外声明。

## 2.2 构造器还是模型

两条路都能查，选哪个看要不要「模型能力」：

```go
// 构造器：只要数据，不需要模型行为
rows, err := db.Table(conn, "product").
	Field("id", "name", "price").
	Where("stock", ">", 0).
	Order("id").Limit(10).
	Select()          // []map[string]any

// 模型：要 Save/Delete、软删除、获取器、关联
p, err := orm.Of[Product](conn).Where("id", 1).Find()   // *Product
```

判断标准：

| 你要做什么 | 用哪个 |
|---|---|
| 列表展示、统计、导出 | 构造器（`[]map` 直接给模板或 JSON） |
| 读一条然后改、删、走事件 | 模型 |
| 需要软删除条件 | 模型（`Of[T]` 自动带 `deleted_at IS NULL`） |
| 需要关联预载 | 模型（`With`） |
| 批量更新几万行 | 构造器（`db.Table(...).Where(...).Update(...)`） |

批量操作用构造器是有意的：**显式写出表名，你就知道自己在绕过模型层**（不触发事件、不走软删除）。这个提示很重要。

## 2.3 查询链

`db.Query` 与 `orm.Model[T]` 的方法名完全一致：

```go
q := orm.Of[Post](conn).
	Where("status", 1).
	WhereIn("author_id", []any{1, 2}).
	WhereTime("created_at", "month").
	Order("id desc").
	Limit(10, 20)
```

**写时复制**：每次链式调用返回新对象。

```go
base := orm.Of[Post](conn).Where("status", 1)
a, _ := base.Where("type", "news").Select()    // base 没有被修改
b, _ := base.Where("type", "blog").Select()    // 两次互不影响
```

想共享基础条件就封装成函数：

```go
published := func() *orm.Model[Post] {
	return orm.Of[Post](conn).Where("status", 1)
}
```

## 2.4 关联：三种最常见的

```go
// 一对多：order.id ← order_item.order_id
func (o *Order) Items() *orm.HasMany[OrderItem] {
	return orm.HasManyOf[OrderItem](o, "items", "order_id", "id")
}

// 从属：order_item.product_id → product.id
func (i *OrderItem) Product() *orm.BelongsTo[Product] {
	return orm.BelongsToOf[Product](i, "product", "product_id", "id")
}
```

参数顺序容易记混，记这个：**`(owner, 关联名, 外键, 本地键)`**。

- `HasMany` / `HasOne`：外键在**子表**，本地键在**父表**（通常是 `id`）
- `BelongsTo`：外键在**父表**（当前表），本地键在**对端表**（通常是 `id`）

关联名必须显式写（`"items"`）：Go 拿不到「调用时的方法名字符串」。

## 2.5 预载：避免 N+1

```go
// ✗ 每个订单查一次明细：1 + N 次查询
orders, _ := orm.Of[Order](conn).Select()
for _, o := range orders {
	items, _ := o.Items().Get()
}

// ✓ 一次 IN 查询 + 内存分桶：2 次查询
orders, _ := orm.Of[Order](conn).With("items").Select()
for _, o := range orders {
	if v, ok := o.Relation("items"); ok {
		items := v.([]*OrderItem)
	}
}
```

查询次数是确定的，不是「大概更快」：

| 方式 | 10 个订单 | 查询次数 |
|---|---|---|
| 循环 `Get()` | 每个订单一次 | 11 |
| `With("items")` | 一次 IN + 分桶 | 2 |

嵌套预载也是每层一次：`With("items.product")` 对 10 个订单的 30 条明细，共 3 次查询（订单、明细、商品）。

**`Relation` 返回 `any` 需要断言**——Go 不支持泛型方法。嫌麻烦就直接用描述符：

```go
items, err := o.Items().Get()    // 预载过就直接读缓存，零 SQL
```

## 2.6 关联统计：只想要数字时别预载

后台列表页常要「这个用户有几单、共多少钱」。用 `With` 预载全部订单再在内存里算，
等于把几千行数据搬进内存只为求一个和。

```go
list, _ := orm.Of[User](conn).
	WithCount("orders").              // 几单
	WithSum("orders", "amount").      // 总额
	WithMax("orders", "amount").      // 最大单笔
	Paginate(1, 15)

for _, u := range list.Items {
	u.RelationCount("orders")          // int64
	u.RelationSum("orders", "amount")  // float64
}
```

`ToMap()` 会自动带上，键名与 ThinkPHP 一致：

```go
u.ToMap()["orders_count"]        // 条数
u.ToMap()["orders_sum_amount"]   // 合计
```

| 方式 | 15 个用户 × 几十单 | 查询次数 |
|---|---|---|
| `With("orders")` + 内存汇总 | 把全部订单读进内存 | 2（但传输量大） |
| `WithCount` / `WithSum` | 只回传聚合值 | 2（传输量极小） |

四种关联都支持，只是 SQL 形态不同——`BelongsToMany` 与 `HasManyThrough`
会 join 中间表，这一点框架替你处理了。

**金额用 float64 的提醒**：`RelationSum` 返回 `float64`，适合展示与排序，
**不适合记账**。需要分毫不差的对账，请在自己的表里存整数分，或用 `decimal` 类型。

## 2.7 输出：ToMap 而不是直接给模型

模板和 JSON 都建议传 `ToMap()` 的结果：

```go
list := make([]map[string]any, 0, len(page.Items))
for _, p := range page.Items {
	list = append(list, p.ToMap())
}
```

原因有三：

1. **获取器生效**。`GetStatusTextAttr` 定义的 `status_text` 只在 `ToMap` / `Attr` 时计算。
2. **`Hidden` / `Visible` 生效**。直接给模型的话，`password` 字段会原样出现在 JSON 里。
3. **结构稳定**。模型加字段不会意外改变 API 响应。

```go
p.Hidden("deleted_at", "updated_at").ToMap()
p.Visible("id", "name").ToMap()
p.Append("extra_field").ToMap()      // 把获取器产生的虚拟字段加进来
```

## 2.8 分页

```go
page, err := orm.Of[Product](conn).Where("name", "like", "%"+kw+"%").
	Order("id").Paginate(cur, 6)

page.WithContext(ctx.URL.Path, ctx.URL.Query())   // 保留搜索参数

return ctx.View("product/index", map[string]any{
	"list": list,
	"page": page,
})
```

模板里 `{$page.HTML}` 直接输出分页条（返回 `template.HTML`，不会被二次转义）。

两个细节：

- 第 1 页的链接是 `/product` 而不是 `?page=1`，同一个内容不会有第二个 URL
- 当前页渲染成 `<span>` 而不是 `<a>`，避免用户点到自己

## 2.9 `Find` 未命中返回 `(nil, nil)`

```go
p, err := orm.Of[Product](conn).Where("id", 999).Find()
if err != nil {
	return nil, err          // 数据库出错
}
if p == nil {
	return nil, rise.Abort(404, "商品不存在")   // 没这条数据
}
```

这是与 ThinkPHP 的 `find()` 返回 `null` 一致的行为。**不要写成 `if p.ID == 0`**——那会把「没查到」和「查到了但 ID 是 0」混为一谈。

下一篇：[事务与并发](03-transaction.md)——下单为什么不超卖。
