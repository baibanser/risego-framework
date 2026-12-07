# 1. 第一个页面

> 目标：理解一个请求从入口到响应的完整路径，知道每个文件该放什么。

## 1.1 目录就是架构

```
myshop/
├── main.go                  入口：Boot → 注册路由 → Run
├── config/                  YAML 配置，一个文件一个关注点
│   ├── app.yaml
│   ├── database.yaml
│   ├── cache.yaml
│   └── session.yaml
├── route/
│   └── web.go               全部路由，显式声明
├── app/
│   ├── cmd/                 自定义命令（go run . xxx）
│   └── shop/
│       ├── controller/      控制器
│       └── model/           模型
├── middleware/              应用自己的中间件
├── view/                    模板
│   ├── layout/
│   └── shop/
└── runtime/                 日志、缓存、会话（自动生成，进 .gitignore）
```

**没有 `internal/`**：应用代码不会给别人 import，不需要这层。框架自己的 `internal/` 是为了防止外部依赖它的实现细节，那是另一回事。

**`app/<模块>/` 这层**是为了多模块。单模块项目里它看起来多余，但等你要加一个 `/admin` 或 `/api`，把它挪进去比事后新建目录便宜。

## 1.2 入口只有一件事

```go
func main() {
	app := rise.New()
	if err := app.Boot(rise.WithBasePath(".")); err != nil {
		log.Fatal(err)
	}
	defer app.Close()                       // 必须：释放连接池与日志句柄

	route.Register(app)                     // 路由要在命令之前注册
	k := console.New(app).Add(cmd.Hello())
	if len(os.Args) > 1 {
		os.Exit(k.Run(os.Args[1:]))          // 有参数 → 命令
	}

	if err := app.Run(); err != nil {        // 无参数 → HTTP 服务
		log.Fatal(err)
	}
}
```

`defer app.Close()` 不是可选的。忘了它，进程退出时数据库连接和日志缓冲不会 flush——日志里最后几条请求会丢，而且不会有任何提示。

## 1.3 配置：文件打底，环境变量覆盖

```yaml
# config/app.yaml
app:
  name: myshop
  debug: true
  addr: 127.0.0.1:8000
```

```bash
APP_ADDR=127.0.0.1:9000 APP_DEBUG=false go run .
```

规则：**点路径转大写下划线**。`app.addr` → `APP_ADDR`，`database.pool.max` → `DATABASE_POOL_MAX`。

**环境变量只覆盖已存在的键，不新增结构。**

```bash
APP_DEUBG=true     # 拼错了 → 不生效，但也不会悄悄创造一个没人读的配置项
```

代价是不能只靠 env 从零构造配置。但配置文件本来就该有默认骨架，这个交换是值的——**拼错变量名时你希望它报错，而不是静默无效**。

读取：

```go
addr := ctx.Config().String("app.addr", "0.0.0.0:8000")   // 带默认值
max  := ctx.Config().Int("database.pool.max", 20)
```

全部配置键的权威清单（键名/类型/默认值/环境变量映射）在
[`docs/configuration.md`](../configuration.md)，查配置先去那里。

### Trace 面板：一行配置开启

`config/app.yaml` 写 `trace: true`（debug 模式下）即可在页面底部得到
请求耗时 / SQL 条数与原文 / 命中的路由面板，业务代码零接线：

```yaml
app:
  debug: true
  trace: true     # 生产环境（env=production）默认禁止 debug（配置写 true 会拒绝启动），面板自动失效
```

默认只显示表名和耗时；要在面板里看 SQL 原文（开发期推荐），把
`database.log_sql` 打开。面板是 Trace 中间件的自动挂载，手动控制
（自定义采样、只对部分路由开）时仍可自己 `app.Use(trace.Middleware(...))`。

## 1.4 路由：显式声明，没有魔术

```go
func Register(app *rise.App) {
	product := controller.NewProduct()
	app.Get("/", product.Index).Name("product.index")
	app.Get("/product/:id", product.Show).Name("product.show")
	app.Post("/order", order.Create).Name("order.create")

	app.Group("/admin", func(g *rise.Group) {
		g.Use(middleware.RequireAdmin)
		g.Get("/orders", auth.Orders)
	})
}
```

三个要点：

**① 没有自动扫描。** `app.Get("/", product.Index)` 就是一次普通函数调用，`product.Index` 是方法值。签名不符**编译期**报错，不是运行期 404。

**② 静态段先于参数段。** `/orders` 要在 `/order/:id` 之前注册，否则 `/orders` 会被当成 `:id = "orders"`。

**③ `.Name()` 给路由命名**，之后可以反查地址：

```go
app.URL("product.show", map[string]any{"id": 7})    // /product/7
```

改名或改路径时地址生成跟着走，不用全局搜索字符串。

## 1.5 响应：返回什么就输出什么

handler 的签名只有一个：

```go
func(c *rise.Context) (any, error)
```

第一个返回值决定输出格式：

| 返回 | 输出 |
|---|---|
| `map` / `slice` / `struct` | JSON |
| `string` | HTML（`text/html`） |
| `*template.HTML` | HTML 原样输出（模板渲染的产物） |
| `io.Reader` | 流式透传 |
| `*rise.Response` | 接管状态码与响应头 |
| `nil` | 不输出（handler 自己写了响应） |

```go
func (c *Product) Index(ctx *rise.Context) (any, error) {
	// 返回数据 → 自动 JSON
	return map[string]any{"ok": true}, nil

	// 渲染模板 → HTML
	// return ctx.View("product/index", data)

	// 指定状态码
	// return ctx.JSON(map[string]any{"id": 1}, 201), nil
}
```

**不需要手写 `c.JSON(...)`。** 那个方法只在要指定状态码时用。这样 90% 的接口 handler 就是「查数据、return」。

## 1.6 错误：Abort 把状态码带回渲染器

```go
func (c *Product) Show(ctx *rise.Context) (any, error) {
	p, err := orm.Of[model.Product](conn).Where("id", id).Find()
	if err != nil {
		return nil, err                                  // 500，细节只进日志
	}
	if p == nil {
		return nil, rise.Abort(404, "商品不存在")          // 404，消息给用户看
	}
	return p.ToMap(), nil
}
```

`rise.Abort(code, msg)` 构造一个带状态码的错误。统一错误渲染器决定它长什么样：

- 调试模式（`app.debug: true`）→ HTML 错误页，带堆栈与请求信息
- 生产模式 → JSON `{"code":404,"msg":"..."}`
- AJAX 请求（`X-Requested-With`）→ 永远是 JSON

**非 `Abort` 的错误一律当 500**，消息固定为 `internal server error`。这是有意的：内部错误细节（SQL、文件路径）不该出现在响应里。

## 1.7 这一篇的检查清单

- [ ] `defer app.Close()` 写了
- [ ] 静态路由段在参数段之前注册
- [ ] 生产配置里 `app.debug: false`
- [ ] `runtime/` 在 `.gitignore` 里
- [ ] 环境变量拼写检查：改一个值，确认真的生效了

下一篇：[数据与关联](02-data.md)
