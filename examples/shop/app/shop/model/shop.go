// Package model 是示例商店的数据模型。
package model

import (
	"time"

	"github.com/baibanser/risego-framework/orm"
)

// Product 商品。
type Product struct {
	orm.Base

	ID        int64     `db:"id" pk:"true"`
	Name      string    `db:"name"`
	Price     float64   `db:"price"`
	Stock     int       `db:"stock"`
	CreatedAt time.Time `db:"created_at"`
}

// InStock 报告是否有货（业务方法，不是框架约定）。
func (p *Product) InStock() bool { return p.Stock > 0 }

// Order 订单。
//
// 表名是 shop_order 而不是 order：ORDER 是 SQL 保留字，虽然框架会给标识符加引号，
// 但让表名本身避开保留字更省心。这里用 TableName() 显式声明，
// 演示「类型名推断不出来时怎么办」。
type Order struct {
	orm.Base

	ID        int64     `db:"id" pk:"true"`
	UserID    int64     `db:"user_id"`
	Total     float64   `db:"total"`
	Status    int       `db:"status"`
	CreatedAt time.Time `db:"created_at"`
}

// TableName 对应 ThinkPHP 的 protected $table。
func (Order) TableName() string { return "shop_order" }

// Items 一对多：shop_order.id ← order_item.order_id。
func (o *Order) Items() *orm.HasMany[OrderItem] {
	return orm.HasManyOf[OrderItem](o, "items", "order_id", "id")
}

// GetStatusTextAttr 获取器：状态文案。
//
// status_text 没有对应列，所以入参是 nil，从接收者读 Status。
func (o *Order) GetStatusTextAttr(any) any {
	switch o.Status {
	case 1:
		return "待发货"
	case 2:
		return "已发货"
	case 3:
		return "已完成"
	}
	return "未知"
}

// OrderItem 订单明细。
type OrderItem struct {
	orm.Base

	ID        int64   `db:"id" pk:"true"`
	OrderID   int64   `db:"order_id"`
	ProductID int64   `db:"product_id"`
	Title     string  `db:"title"` // 下单时的商品名快照
	Price     float64 `db:"price"` // 下单时的单价快照
	Qty       int     `db:"qty"`
}

// Product 从属关联：order_item.product_id → product.id。
func (i *OrderItem) Product() *orm.BelongsTo[Product] {
	return orm.BelongsToOf[Product](i, "product", "product_id", "id")
}

// Subtotal 小计。
func (i *OrderItem) Subtotal() float64 { return i.Price * float64(i.Qty) }

// AdminUser 后台用户。
type AdminUser struct {
	orm.Base

	ID       int64  `db:"id" pk:"true"`
	Username string `db:"username"`
	// 演示用：真实项目请存 bcrypt/argon2 哈希，不要存明文
	Password string `db:"password"`
	Name     string `db:"name"`
}
