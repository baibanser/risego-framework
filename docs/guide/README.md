# RiseGo 指南

> 写给要上手的人：**每一步都能跑**。配套代码在 [`examples/shop`](../../examples/shop)。

## 从这里开始

| 篇目 | 你会得到什么 | 对应代码 |
|---|---|---|
| [1. 第一个页面](01-start.md) | 项目结构、配置优先级、路由与响应协商 | `examples/shop` 全部 |
| [2. 数据与关联](02-data.md) | 模型、查询构造器、关联、预载与 N+1 | `app/shop/model` |
| [3. 事务与并发](03-transaction.md) | 库存扣减为什么不超卖（含压测数据） | `app/shop/controller` 的 `Create` |
| [4. 登录与中间件](04-auth.md) | 会话、中间件短路、错误处理 | `middleware/auth.go` |

四条路径都是同一个可运行项目的一部分，建议按顺序读——后面的例子会用到前面的约定。

## 三分钟跑起来

```bash
cd examples/shop
go run .                    # http://127.0.0.1:8000
```

需要本地 PostgreSQL（连接信息在 `config/database.yaml`）。首次启动会自动建表并灌入 3 件商品与 1 个后台账号：

```
/            商品列表（搜索 + 分页）
/product/2   商品详情 + 下单
/orders      我的订单
/admin/login 后台登录（admin / admin123）
```

换端口用环境变量（配置系统支持 env 覆盖）：

```bash
APP_ADDR=127.0.0.1:9000 go run .
```

## 从零建一个自己的项目

```bash
rise new myshop            # 生成骨架，自动是 Go 模块并 tidy
cd myshop
rise make:controller index/Order   # 生成控制器，自动注册路由
rise db:inspect --out app/model    # 从现有库生成模型（含外键关联）
go run .
```

## 这个框架的取舍

如果你的项目属于下面这些情况，它可能不合适：

- 需要重度依赖 Go 生态的第三方中间件（框架的中间件签名是自定义的，接入标准库生态需要适配）
- 需要 GraphQL / gRPC 优先（这是 HTTP + 模板的框架）
- 团队没有 ThinkPHP 背景（对齐 TP 心智带来的便利，对你就是额外的约定）

如果是从 TP 迁过来的项目，先读 [迁移指南](../migration-guide.md)，那是逐条对照的手册；本指南讲的是「怎么写好」，迁移指南讲的是「原来那样写现在该怎么写」。
