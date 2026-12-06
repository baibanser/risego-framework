# 3. 事务与并发

> 目标：搞清「下单扣库存」为什么不会超卖，以及什么情况下会。
> 这一篇是示例里最值得读的部分——它展示的是**并发正确性**，不是 API 用法。

## 3.1 下单要做三件事

```
1. 扣库存      product.stock -= qty
2. 建订单      INSERT shop_order
3. 建明细      INSERT order_item
```

三件事必须同生共死。少做一件，数据就不一致：扣了库存没建订单 → 商品凭空消失；建了订单没扣库存 → 超卖。

事务解决这个：

```go
err := conn.Transaction(ctx.Context(), func(tx *pgx.Tx) error {
	// 三个操作都用 tx 而不是 conn
	return nil
})
```

回调返回 `nil` 提交，返回错误回滚。**不需要手写 `Begin` / `Commit` / `Rollback`**——漏掉 `Rollback` 是这类代码最常见的 bug。

## 3.2 事务里怎么用模型

`*pgx.Tx` 实现了 `db.Conn`，所以可以直接传给 `orm.Of`：

```go
orm.Of[model.Product](tx).Where("id", id).Find()
orm.Of[model.Order](tx).Create(order)
```

**与用连接时完全一样**。这是接口设计带来的好处：模型层不关心自己在事务里还是外面。

如果拿错了——事务里用了 `conn` 而不是 `tx`——查询会走连接池的另一条连接，**不在事务里**，回滚时不会撤销。这类错误不会报错，只会让数据悄悄不一致。

## 3.3 扣库存：为什么不能「先读再写」

看起来最自然的写法：

```go
p, _ := orm.Of[Product](tx).Where("id", id).Find()
if p.Stock < qty {
	return errOutOfStock
}
p.Stock -= qty
p.Save()
```

**这个写法在并发下会超卖。** 两个请求同时读到 `stock = 1`，都认为够，都执行 `stock = 0`，卖出 2 件。

要修就得加锁：

```go
// 悲观锁：锁住这一行，直到事务结束
conn.QueryRow(ctx, "SELECT stock FROM product WHERE id = $1 FOR UPDATE", id).Scan(&stock)
```

能work，但会**串行化同一商品的并发请求**——10 个用户抢 1 件商品，9 个人在排队等锁。

更简单的方案：让「判断」和「扣减」在一条语句里完成。

```go
res, err := tx.Exec(ctx.Context(),
	`UPDATE product SET stock = stock - $1 WHERE id = $2 AND stock >= $1`,
	qty, productID,
)
if err != nil {
	return err
}
if res.RowsAffected() == 0 {
	return errOutOfStock      // 没更新到 → 库存不够
}
```

数据库保证这条语句是原子的。`RowsAffected() == 0` 就是「库存不足」的判据——**不需要先查一次**。

代价：拿不到扣减前的库存值。需要的话在扣减之后再查一次（同一个事务里，值一定是你扣完的）。

## 3.4 压测验证

示例里商品 1 的库存是 12。发 20 个并发请求，每个买 1 件：

```bash
seq 1 20 | xargs -P 20 -I{} curl -s -o /dev/null -w "%{http_code}\n" \
  -X POST -d "product_id=1&qty=1" http://127.0.0.1:8000/order | sort | uniq -c
```

实际结果：

```
  12 302      ← 成功下单
   8 409      ← 库存不足被拒
```

```
下单后库存：0
```

**恰好 12 个成功，库存精确归零，没有超卖。**

如果换成「先读再写」的写法，同样的压测大概率会出现负库存或超卖。这不是理论问题——本地跑一次就能看到。

## 3.5 业务错误 vs 系统错误

```go
if err != nil {
	if errors.Is(err, errOutOfStock) {
		return nil, rise.Abort(409, "库存不足，换个数量试试")   // 用户能理解
	}
	return nil, err                                          // 500，细节进日志
}
```

用 sentinel error（`var errOutOfStock = errors.New(...)`）而不是字符串比较：

- 事务回滚后要靠它区分「业务拒绝」和「数据库出错」
- 字符串比较在错误被包装后（`fmt.Errorf("...: %w", err)`）会失效，`errors.Is` 不会

**库存不足不是异常**，是正常业务分支。它该返回 409 让用户重试，而不是 500 打到告警群里。

## 3.6 嵌套事务

`Transaction` 可以嵌套，内层用 SAVEPOINT：

```go
conn.Transaction(ctx, func(tx *pgx.Tx) error {
	// ... 主流程
	if err := tx.Transaction(ctx, func(inner *pgx.Tx) error {
		return doSomethingRisky(inner)     // 失败只回滚到这里
	}); err != nil {
		// 内层失败，外层可以继续或整体回滚
	}
	return nil
})
```

用于「次要操作失败不该拖垮主流程」的场景，比如下单成功后写操作日志失败——日志可以丢，订单不能丢。

## 3.7 什么时候不需要事务

单条语句不需要——数据库本身就是原子的。

```go
// 一条 INSERT，不需要事务包
orm.Of[Comment](conn).Create(&c)
```

过度使用事务的代价：占用连接更久、锁范围更大、死锁概率更高。**只在「多个写操作必须一起成功」时才用。**

## 3.8 检查清单

- [ ] 事务里所有模型/查询都用 `tx`，没有漏用 `conn` 的地方
- [ ] 条件更新后检查 `RowsAffected()`，不是依赖之前查到的值
- [ ] 业务错误用 sentinel error，返回 4xx；其他错误返回 500
- [ ] 回调里没有 `panic`（会跳过后面的回滚逻辑吗？——不会，`defer` 保证回滚，但 panic 会传到框架的 Recover 中间件，响应是 500）
- [ ] 事务里没有慢操作（HTTP 请求、大文件读写）—— 会让锁持有时间变长

下一篇：[登录与中间件](04-auth.md)
