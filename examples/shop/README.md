# 示例商店

配套 [指南](../../docs/guide/README.md) 的可运行项目。演示事务扣库存、关联预载、分页、会话鉴权。

```bash
go run .                                    # http://127.0.0.1:8000
APP_ADDR=127.0.0.1:9000 go run .            # 换端口
go run . route:list                          # 看路由
go run . list                                # 看命令
```

## 页面

| 路径 | 说明 |
|---|---|
| `/` | 商品列表（搜索 + 分页） |
| `/product/:id` | 商品详情 + 下单 |
| `/orders` | 我的订单 |
| `/order/:id` | 订单详情（预载明细） |
| `/admin/login` | 后台登录（admin / admin123） |
| `/admin/orders` | 订单管理（中间件保护） |

## 值得看的代码

| 文件 | 看点 |
|---|---|
| `app/shop/controller/shop.go` 的 `Order.Create` | 事务 + 条件更新扣库存，为什么不会超卖 |
| `app/shop/model/shop.go` | `TableName()` 覆盖、关联声明、获取器 |
| `middleware/auth.go` | 中间件短路与 `c.Abort()` |
| `route/web.go` | 静态段先于参数段、分组中间件 |

## 验证不超卖

商品 1 初始库存 12，发 20 个并发请求各买 1 件：

```bash
seq 1 20 | xargs -P 20 -I{} curl -s -o /dev/null -w "%{http_code}\n" \
  -X POST -d "product_id=1&qty=1" http://127.0.0.1:8000/order | sort | uniq -c
```

期望：12 个 302（成功）、8 个 409（库存不足），库存精确归零。

## 注意

- 首次启动自动建表并灌入示例数据（`CREATE TABLE IF NOT EXISTS`，幂等）
- 后台密码存的是明文，**仅为演示**，真实项目请用 bcrypt / argon2
- 没有 CSRF token 与限流，见 [指南 4.7](../../docs/guide/04-auth.md)
