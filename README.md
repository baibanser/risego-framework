# RiseGo

[![CI](https://github.com/baibanser/risego-framework/actions/workflows/ci.yml/badge.svg)](https://github.com/baibanser/risego-framework/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/baibanser/risego-framework.svg)](https://pkg.go.dev/github.com/baibanser/risego-framework)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

> 用 Go 复刻 ThinkPHP 5.1 的心智模型，而不是翻译它的代码。

**状态：v0.4.0（可迁移）。** 相对 v0.3.x 补齐了——响应收尾钩子正式化
（`c.OnResponseFlush`，替代 `WithResponseFlusher` 临时机制）、`Download`
流式化（Range 断点续传/条件请求）、`Negotiate` 流式出口（控制器可直接
`return io.Reader`）、会话 ID 轮换（`Session.Regenerate`）、HTTP Server
超时默认防护、上传 MIME 嗅探、基准回归门禁、兼容性策略与依赖方向门禁。
注意本版含 breaking 变更（签名 Cookie 格式、缓存引用语义等），升级前
请读 CHANGELOG 的 Breaking Changes 节。

覆盖率见 [`docs/coverage-matrix.md`](docs/coverage-matrix.md)：对照 ThinkPHP 5.1
逐行标注实现状态，标 ❌ 的都有理由（要么有意降级，要么在 Go 里有更好的替代）。

- 运行时：Go 1.27+ / PostgreSQL 18（MySQL 方言仅 SQL 生成层实验，运行时仅支持 PostgreSQL）
- 模块：`github.com/baibanser/risego-framework`
- 许可证：[Apache-2.0](LICENSE)
- 上游规划：[`docs/risego-plan-v1.0.md`](../docs/risego-plan-v1.0.md)

**文档**

| 文档 | 内容 |
|---|---|
| [指南](docs/guide/README.md) | 四篇入门：项目结构 / 数据与关联 / 事务与并发 / 登录与中间件 |
| [配置参考](docs/configuration.md) | 全部配置键权威清单：键名 / 类型 / 默认值 / 环境变量映射 |
| [从 ThinkPHP 迁移](docs/migration-guide.md) | 逐条对照 + 五处思维转变 + 检查清单 |
| [基准数据](docs/benchmarks.md) | 路由/调度/全链路，以及如何解读 |
| [参与开发](CONTRIBUTING.md) | 环境、测试约定、代码约定 |
| [API 冻结审查](docs/api-review.md) | 改了什么、为什么不改、稳定性承诺 |
| [变更日志](CHANGELOG.md) | 版本与已知限制 |
| [M0 评审](docs/m0-review.md) · [M3 数据层](docs/m3-notes.md) · [M4 模型](docs/m4-notes.md) · [M5 输入输出](docs/m5-notes.md) · [M6 模板](docs/m6-notes.md) · [M7 工具](docs/m7-notes.md) | 各阶段实现决策与踩坑记录 |

---

## 这是什么

一个全栈 Web 框架，目标是让写了多年 ThinkPHP 5.1 的团队**换语言不换思维**：

| 你现在写 | RiseGo 里写 |
|---|---|
| `Db::name('user')->where('id', 1)->find()` | `db.Table(conn, "user").Where("id", 1).Find()` |
| `User::get(1)` / `$user->save()` | `orm.Of[User](conn).Where("id", 1).Find()` / `u.Save()` |
| `input('id')` | `c.Input("id")` |
| `return ['a' => 1]`（自动 JSON） | `return map[string]any{"a": 1}` |
| `Config::get('app.name')` | `config.String("app.name")` 或 `c.Config().String("app.name")` |
| `Log::error('x')` | `log.Error("x")` 或 `c.Log().Error("x")` |
| `Route::get('/x', 'index/User/read')` | `app.Get("/x", user.Read)` |

不复用、不翻译任何 PHP 代码，只对齐 **API 名称、参数顺序、行为语义**。

### v0.2.0 新增

```go
// 关联统计：后台列表页常要「几单、共多少钱」，不必预载全部子记录
orm.Of[User](conn).WithCount("orders").WithSum("orders", "amount").Paginate(1, 15)
u.ToMap()["orders_sum_amount"]

// 查询范围与搜索器：把「已发布 + 按标题搜」这类条件定义在模型上
orm.Of[Article](conn).Scope("published").Search(c.Query()).Paginate(1, 15)

// 原子 upsert：统计写入不再「先查再插」丢数据
db.Table(conn, "counter").OnConflict("date", "channel").
    DoUpdate(map[string]any{"hits": db.Raw(`counter.hits + 1`)}).
    Insert(map[string]any{"date": d, "channel": ch, "hits": 1})

// 域名路由：同一进程按 Host 分发
app.Domain("admin.example.com", func(d *rise.Host) { d.Get("/user", admin.List) })
app.Domain("*.example.com", func(d *rise.Host) { d.Get("/", tenant.Home) })  // c.PanDomain() 取子域名

// 开发期 Trace 面板 + 慢 SQL 告警（生产配 database.slow_threshold）
app.Use(trace.Middleware(trace.Options{Enabled: app.IsDebug()}))
```

## 安装

```bash
go get github.com/baibanser/risego-framework@latest     # 作为库使用

go install github.com/baibanser/risego-framework/cmd/rise@latest   # 安装 CLI
```

或从源码构建（版本号由 `git describe` 注入）：

```bash
git clone https://github.com/baibanser/risego-framework
cd risego-framework && make build   # → bin/rise
```

## 快速开始（推荐）

```bash
# 1. 编译 CLI（或 make build / go install）
go build -o rise ./cmd/rise

# 2. 创建应用
./rise new demo

# 3. 运行
cd demo && ../rise run
# → http://127.0.0.1:8000
```

生成的目录：

```
demo/
├── main.go                     # 入口
├── app/index/controller/       # 控制器
├── config/app.yaml             # 配置
├── route/web.go                # 路由注册
└── runtime/log/                # 日志（自动生成）
```

常用命令：

```bash
rise run [addr]                 # 启动（等价 go run .）
rise route:list                 # 列出路由
rise make:controller index/User # 生成控制器，并自动注册路由
rise route:gen                  # 扫描 app/*/controller 重新生成路由
rise db:inspect                 # 读库结构生成模型（含外键关联、软删除、可空指针）
rise make:model index/Post      # 单表生成到 app/index/model
```

## 完整示例

两个可运行项目，分别对应两份文档：

| 项目 | 配哪份文档 | 内容 |
|---|---|---|
| [`examples/blog`](examples/blog) | [迁移指南](docs/migration-guide.md) | TP 风格模块：分页、搜索、关联、验证、软删除、布局继承模板 |
| [`examples/shop`](examples/shop) | [指南](docs/guide/README.md) | 事务扣库存（含并发验证）、关联预载、会话鉴权、中间件 |

```bash
cd examples/shop && go run .     # http://127.0.0.1:8000
cd examples/blog && go run .
```

## 手工搭建

```go
package main

import (
	"log"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/exception"
)

func main() {
	app := rise.New()
	if err := app.Boot(rise.WithBasePath(".")); err != nil {
		log.Fatal(err)
	}
	defer app.Close()

	app.SetErrorRenderer(&exception.Renderer{Debug: app.IsDebug()})

	app.Get("/", func(c *rise.Context) (any, error) {
		return map[string]any{"app": c.Config().String("app.name")}, nil
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
```

配套文件：

```yaml
# config/app.yaml
app:
  name: risego-demo
  env: local
  debug: true
  addr: 127.0.0.1:18080
log:
  level: debug
```

```bash
# .env —— 真实环境变量永远优先
APP_DEBUG=true
DATABASE_HOST=127.0.0.1
```

完整可运行示例：[`examples/basic`](examples/basic)。

## 命令行命令

应用里加一个命令，对应 TP 的 `php think`：

```go
// app/cmd/clean.go
func CleanLogs() console.Command {
    return console.Command{
        Name:  "log:clean",
        Usage: "log:clean [--days 7]",
        Desc:  "清理 N 天前的日志",
        Flags: []console.Flag{{Name: "days", Short: "d", Default: "7", Usage: "保留天数"}},
        Run: func(c *console.Context) error {
            c.Printf("清理 %d 天前的日志\n", c.FlagInt("days"))
            return nil
        },
    }
}
```

```go
// main.go
k := console.New(app)
k.Add(cmd.CleanLogs())
if len(os.Args) > 1 {
    os.Exit(k.Run(os.Args[1:]))
}
app.Run()
```

```bash
go run . log:clean --days 30
go run . list            # 看有哪些命令
go run . help log:clean  # 看某个命令的选项
```

未声明的选项会直接报错（`--day` 拼错不会静默跑成默认值）。内置 `list` 与 `route:list`。

## 从现有库生成模型

```bash
rise db:inspect                  # 全部表 → app/model
rise db:inspect post comment     # 只生成指定表
rise make:model index/Post       # 单表 → app/index/model
```

生成的内容包括：字段与类型、主键标签、可空列的指针类型、`jsonb` 的 cast、`deleted_at` 的软删除嵌入、
**双向关联**（外键 → `BelongsTo` + `HasMany`）、`TableName()`（类型名与表名不一致时）。

已存在的文件默认跳过（模型要手改），`--force` 才覆盖。

## 数据库

```go
conn, err := ctx.DB()                     // 延迟连接：首次用到才建池
rows, err := db.Table(conn, "user").Where("status", 1).Select()

users, err := orm.Of[User](conn).Where("status", 1).Select()
err = conn.Transaction(ctx.Context(), func(tx *pgx.Tx) error {
	return orm.Of[User](tx).Create(&u)     // 事务内的模型，直接传 tx
})
```

已在真实 PostgreSQL 18 上验证：`RETURNING`、`$n` 占位符、嵌套条件、`IN`/`BETWEEN`、`jsonb`、`WhereTime`、事务与 SAVEPOINT、模型 CRUD。

**方言层**：`db.Query` 只生成结构，引用/占位/分页/取主键/时间函数交给 `db.Grammar`。PostgreSQL 内置为默认；MySQL 有独立实现（`db/grammar/mysql`，实验性，仅 SQL 字符串测试）。运行时执行层（`App.DB`、事务、连接池）仅接入 PostgreSQL，不能通过配置切换方言。

## 开发

```bash
make            # lint + test
make race       # go test -race ./...（提交前必须过）
make smoke      # rise new 一个临时项目 → 构建 → 生成路由 → 再构建
make bench      # 基准测试
```

CI 跑同一套，外加 staticcheck 与多平台构建。详见 [CONTRIBUTING.md](CONTRIBUTING.md)。

## 测试

```go
func TestPing(t *testing.T) {
	a := risetest.New(t) // 隔离的应用：独立配置、独立容器、静默日志
	a.Get("/ping", func(c *rise.Context) (any, error) { return "pong", nil })

	w := a.Client().Get("/ping")
	a.Client().AssertStatus(w, 200)
}
```

## 当前进度

| 里程碑 | 内容 | 状态 |
|---|---|---|
| M0 | 4 个 API 形态 spike | ✅ 完成，3 处设计修订 |
| M1 | 配置 / 容器 / 日志 / 错误页 / 测试基座 | ✅ 完成 |
| M2 | 命名路由 / URL 反查 / 405+OPTIONS / 参数绑定 / **脚手架与 CLI** | ✅ 完成 |
| M3 | 数据层（pgx + 查询构造器 + 事务 + 真实 PG 验证） | ✅ 完成 |
| M4 | ORM（关联、时间戳、软删除、获取器） | ✅ 完成（7 类关联 / 嵌套预载 / WithCount） |
| M5 | 验证器 / 分页 / 上传 / Session / Cache | ✅ 完成 |
| M6 | TP 模板语法引擎 | ✅ 核心语法齐备（变量/过滤器/volist/foreach/if/switch/for/include/extend/判断类标签）+ 自定义标签库 `TagLib` 扩展机制 |
| M7 | 控制台 + 代码生成 | ✅ new / run / route:list / make:controller / route:gen / db:inspect / make:model / **console 自定义命令** |

### M0 的关键结论（已影响设计）

1. **`Find()` 返回 `*T` 而不是 `T`** —— 嵌入的 `Base` 需要 `owner` 指针，按值返回会让 `Save()` 改错对象。
2. **新增 `db.Cond`** —— 写时复制与闭包构造器冲突，分组内改用原地追加。
3. **放弃反射调度（F3 = B + C）** —— `reflect.Value.Call` 比直接调用慢约 1000 倍，改为显式注册方法值，M7 用代码生成消除手写成本。

## 目录

```
.
├── app.go             # App：生命周期、路由表、中间件、统一错误渲染
├── context.go         # *rise.Context（替代 $this->request）
├── response.go        # 响应协商（return 什么就输出什么）
├── errors.go          # HttpError / Abort / StatusOf
├── group.go           # 路由分组
├── config/            # YAML + 点语法 + env 覆盖
├── container/         # 服务注册表（并发安全、循环依赖检测）
├── console/           # 控制台内核（命令注册、选项解析，对应 php think）
├── event/             # 事件总线（注册式 Listen/Fire，对应 TP Hook）
├── lang/              # 多语言（lang.Get + 占位符，对应 TP Lang）
├── log/               # 分级日志、按日分文件、JSON 输出
├── exception/         # 调试错误页（堆栈 + 请求信息）
├── risetest/          # 隔离测试应用与请求客户端
├── trace/             # 开发期 Trace 面板中间件 + 慢 SQL 收集
├── db/                # 连接抽象 + 查询构造器
│   └── mock/          # 录音式驱动（M3 由 pgx 实现同一接口）
├── orm/               # Model[T] + 元数据 + Base
├── internal/radix/    # 路由匹配内核
├── internal/schemainspect/ # 库结构扫描（pg_catalog）
├── internal/modelgen/ # 表结构 → Go 模型源码
├── http/binding/      # 参数绑定（类型转换）
├── http/upload/       # 文件上传（路径清理 + 白名单 + 随机名）
├── validate/          # 验证器（30 条规则 + 场景 + 自定义消息）
├── paginate/          # 分页（JSON / HTML 两种输出）
├── cache/             # 缓存（memory / file / redis）+ 类型保真编解码
├── session/           # 会话（memory / file / redis）+ HttpOnly Cookie
├── view/thinktpl/     # ThinkPHP 模板语法 → html/template 编译器
├── db/pgx/            # PostgreSQL 驱动（pgx v5）+ 事务
├── db/grammar/mysql/  # MySQL 方言（实验性，未在真实库验证）
├── scaffold/          # 应用骨架模板（go:embed）
├── cmd/rise/          # CLI：new / run / route:list / make:controller
├── spikes/            # 4 个可运行的形态验证程序
├── examples/basic/    # 最小可运行应用
├── examples/blog/     # 迁移指南的配套示例：分页/搜索/关联/验证/模板/缓存
├── examples/shop/     # 指南的配套示例：事务扣库存/关联预载/会话鉴权
├── tools/             # 仓库工程门禁（depcheck 依赖方向 / doccheck 弃用标记 / docapi）
└── scripts/           # 发版前检查（bench-check 基准回归门禁）
```

## 设计原则

1. **心智同构，语法 Go 化** —— 同名、同参数序、同返回语义优先。
2. **魔术只在启动期** —— 运行时零反射；路由注册是普通函数调用。
3. **显式优于隐式** —— 请求状态经 `*Context` 显式流转，依赖在 `Boot` 时装配。
4. **平台能力替代框架配置** —— 编译期能解决的，不设开关。
5. **任何抽象都能漏底** —— `app.Handler()` 永远是一个 `http.Handler`。

## 开发

```bash
go test ./...                 # 全部测试
go test -race ./...           # 竞态检测
go test -run=XXX -bench=. -benchmem .

go run ./spikes/s1_orm        # 4 个形态验证程序
go run ./spikes/s2_where
go run ./spikes/s3_router
go run ./spikes/s4_response

cd examples/basic && go run . # 启动示例（127.0.0.1:18080）
```
