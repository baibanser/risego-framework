// Package controller 是商店前台。
package controller

import (
	"errors"
	"fmt"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/db/pgx"
	"github.com/baibanser/risego-framework/orm"
	"github.com/baibanser/risego-framework/validate"

	"github.com/baibanser/risego-framework/examples/shop/app/shop/model"
)

const pageSize = 6

// errOutOfStock 是库存不足的业务错误。
//
// 用 sentinel error 而不是字符串：事务回滚后要靠它区分「库存不足」
// 和「数据库出错」，前者该提示用户，后者该打日志。
var errOutOfStock = errors.New("库存不足")

// Product 商品相关页面。
type Product struct{}

// NewProduct 构造控制器。控制器是单实例，只放依赖。
func NewProduct() *Product { return &Product{} }

// Index 商品列表：搜索 + 分页。
func (c *Product) Index(ctx *rise.Context) (any, error) {
	conn, err := ctx.DB()
	if err != nil {
		return nil, rise.Abort(503, "数据库不可用: "+err.Error())
	}

	kw := ctx.Query("kw")
	cur := ctx.InputInt("page", 1)

	m := orm.Of[model.Product](conn)
	if kw != "" {
		m = m.Where("name", "like", "%"+kw+"%")
	}

	page, err := m.Order("id").Paginate(cur, pageSize)
	if err != nil {
		return nil, err
	}
	page.WithContext(ctx.URL.Path, ctx.URL.Query())

	// 模板拿 ToMap 的结果，获取器与 hidden 才会生效
	list := make([]map[string]any, 0, len(page.Items))
	for _, p := range page.Items {
		list = append(list, p.ToMap())
	}

	return ctx.View("product/index", map[string]any{
		"title": "商品",
		"list":  list,
		"page":  page,
		"kw":    kw,
	})
}

// Show 商品详情 + 下单表单。
func (c *Product) Show(ctx *rise.Context) (any, error) {
	id := ctx.InputInt("id")
	conn, err := ctx.DB()
	if err != nil {
		return nil, rise.Abort(503, "数据库不可用: "+err.Error())
	}

	p, err := orm.Of[model.Product](conn).Where("id", id).Find()
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, rise.Abort(404, "商品不存在")
	}

	data := p.ToMap()
	data["title"] = p.Name
	return ctx.View("product/show", data)
}

// Order 订单相关页面。
type Order struct{}

// NewOrder 构造控制器。
func NewOrder() *Order { return &Order{} }

// Create 下单：扣库存 + 建订单 + 建明细，三件事必须同生共死。
//
// 这里的顺序与写法是示例的重点：
//  1. 先扣库存（条件更新，原子），拿到的行数是「是否抢到」的唯一判据
//  2. 库存不足就返回业务错误，事务回滚
//  3. 扣到了再读商品快照价格，最后建订单
func (c *Order) Create(ctx *rise.Context) (any, error) {
	var req struct {
		ProductID int64 `form:"product_id"`
		Qty       int   `form:"qty"`
	}
	if err := ctx.Bind(&req); err != nil {
		return nil, rise.Abort(422, err.Error())
	}

	v := validate.New(map[string]any{
		"product_id": "require|integer|gt:0",
		"qty":        "require|integer|between:1,99",
	}).Label("product_id", "商品").Label("qty", "数量").Scene("create", "product_id", "qty")

	if err := v.Check(ctx.All(), "create"); err != nil {
		return nil, rise.Abort(422, err.Error())
	}

	conn, err := ctx.DB()
	if err != nil {
		return nil, rise.Abort(503, "数据库不可用: "+err.Error())
	}

	var orderID int64
	err = conn.Transaction(ctx.Context(), func(tx *pgx.Tx) error {
		// 扣库存：一条语句完成「判断 + 扣减」，天然原子。
		//
		// 这里没用 db.Query.Update，因为它只接受值，不接受 stock - $1 这样的表达式。
		// 需要「基于当前值的计算」时，裸 SQL 比给构造器加特例更清楚。
		res, err := tx.Exec(ctx.Context(),
			`UPDATE product SET stock = stock - $1 WHERE id = $2 AND stock >= $1`,
			req.Qty, req.ProductID,
		)
		if err != nil {
			return err
		}
		if res.RowsAffected() == 0 {
			return errOutOfStock
		}

		// 事务内直接用 tx 当连接：orm.Of[T](tx) 与 orm.Of[T](conn) 用法完全一致
		p, err := orm.Of[model.Product](tx).Where("id", req.ProductID).Find()
		if err != nil {
			return err
		}
		if p == nil {
			return errors.New("商品不存在")
		}

		order := &model.Order{
			UserID: 1, // 示例不做用户系统，固定 1
			Total:  p.Price * float64(req.Qty),
			Status: 1,
		}
		if err := orm.Of[model.Order](tx).Create(order); err != nil {
			return err
		}

		item := &model.OrderItem{
			OrderID:   order.ID,
			ProductID: p.ID,
			Title:     p.Name, // 快照：商品改名后历史订单不应跟着变
			Price:     p.Price,
			Qty:       req.Qty,
		}
		if err := orm.Of[model.OrderItem](tx).Create(item); err != nil {
			return err
		}

		orderID = order.ID
		return nil
	})

	if err != nil {
		if errors.Is(err, errOutOfStock) {
			// 业务错误：提示用户，不回滚日志
			return nil, rise.Abort(409, "库存不足，换个数量试试")
		}
		return nil, err
	}

	return ctx.Redirect(fmt.Sprintf("/order/%d", orderID)), nil
}

// Index 订单列表。
func (c *Order) Index(ctx *rise.Context) (any, error) {
	conn, err := ctx.DB()
	if err != nil {
		return nil, rise.Abort(503, "数据库不可用: "+err.Error())
	}

	cur := ctx.InputInt("page", 1)
	page, err := orm.Of[model.Order](conn).Order("id desc").Paginate(cur, pageSize)
	if err != nil {
		return nil, err
	}
	page.WithContext(ctx.URL.Path, ctx.URL.Query())

	list := make([]map[string]any, 0, len(page.Items))
	for _, o := range page.Items {
		list = append(list, o.ToMap())
	}

	return ctx.View("order/index", map[string]any{
		"title": "我的订单",
		"list":  list,
		"page":  page,
	})
}

// Show 订单详情：预载明细。
func (c *Order) Show(ctx *rise.Context) (any, error) {
	id := ctx.InputInt("id")
	conn, err := ctx.DB()
	if err != nil {
		return nil, rise.Abort(503, "数据库不可用: "+err.Error())
	}

	o, err := orm.Of[model.Order](conn).With("items").Where("id", id).Find()
	if err != nil {
		return nil, err
	}
	if o == nil {
		return nil, rise.Abort(404, "订单不存在")
	}

	data := o.ToMap()
	data["title"] = fmt.Sprintf("订单 #%d", o.ID)

	if v, ok := o.Relation("items"); ok {
		if items, ok := v.([]*model.OrderItem); ok {
			rows := make([]map[string]any, 0, len(items))
			for _, it := range items {
				m := it.ToMap()
				m["subtotal"] = it.Subtotal()
				rows = append(rows, m)
			}
			data["items"] = rows
		}
	}

	return ctx.View("order/show", data)
}
