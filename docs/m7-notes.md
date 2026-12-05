# M7 · 控制台与代码生成（进行中）

> 日期：2026-12-06 · 目标：CLI 内核、脚手架、控制器/模型生成、路由生成

已完成：`rise new` / `rise run` / `rise route:list` / `rise make:controller` / **`rise route:gen`**。
待完成：`rise make:model`、`db:inspect`、交互式确认。

---

## 一、为什么先做 route:gen

M0 定了 F3 = B + C：控制器路由走**显式注册**，靠**代码生成**消除手写成本。
如果一直没有 C，B 就是"每个方法手写一行"，迁移成本高到没人愿意用。

`rise route:gen` 是让 B 落地的最后一块拼图。

---

## 二、扫描做了什么

```
app/
├── index/controller/index.go
├── index/controller/user.go
└── admin/controller/user.go
        ↓  go/parser（AST，不加载类型信息）
route/gen.go
```

识别规则（全部在 AST 层，不依赖 `go/types`，因此不需要先编译）：

| 项 | 判据 |
|---|---|
| 控制器类型 | 有 `func NewX() *X` 构造函数 |
| 可路由方法 | `func (c *X) M(*rise.Context) (any, error)` |
| 跳过 | 非导出、签名不符、标注 `rise:ignore` |

用 AST 而不是类型检查，是因为多数 `route:gen` 会在"代码刚写完、还没编译通过"时执行。
纯语法解析更宽容，也更快。

---

## 三、路径与命名约定

| 模块 | 类型 | 根路径 | 方法 | 生成 |
|---|---|---|---|---|
| index | Index | `/` | Index | `/` |
| index | User | `/user` | Index / Show | `/user`、`/user/index` / `/user/show` |
| admin | Index | `/admin` | Index | `/admin` |
| admin | User | `/admin/user` | Index | `/admin/user`、`/admin/user/index` |

路由名：根路径转点号 + 方法，如 `user.index`、`admin.user.show`，根控制器是 `home.index`。

**一律用 `Any` 注册**：ThinkPHP 的 action 与方法无关，`/user/read` 用 GET 和 POST 都能进。
需要限定方法时在 `route/web.go` 手写覆盖。

---

## 四、`rise:ignore`：生成与手写的边界

生成器只能处理「方法名即路径」的约定。带参数的路由（`/user/:id`）无法推断，必须手写。

第一版直接生成，结果和 `route/web.go` 里的手写路由**重复注册同一路径**——
`app.Any("/counter")` 与 `app.Get("/counter")` 共存，GET 走手写、POST 走生成，行为诡异。

解决办法不是让生成器去猜，而是给一个显式开关：

```go
// Show 详情。
// rise:ignore  ← 需要路径参数，请在 route/web.go 手写注册
func (c *User) Show(ctx *rise.Context) (any, error) {
```

**显式优于隐式**：生成器不去分析"这个方法像不像 RESTful"，用户也不用猜为什么某条路由没生成。

`rise make:controller` 生成的 `Show` 自带这个标注，并打印需要粘贴的注册片段。

---

## 五、import 别名：多模块避坑

多个模块的控制器包都叫 `controller`：

```go
import (
	"demo/app/index/controller"   // 包名 controller
	"demo/app/admin/controller"   // 也是 controller → 冲突
)
```

生成器统一加模块前缀别名：

```go
import (
	rise     "github.com/baibanser/risego-framework"
	indexctl "demo/app/index/controller"
	adminctl "demo/app/admin/controller"
)
```

局部变量名同理：`indexUser` / `adminUser`；默认模块的入口控制器特殊处理为 `index`。

---

## 六、闭环验证

```bash
rise new demo              # ✓ 已生成 1 条控制器路由
cd demo
rise make:controller index/User
                           # ✓ Index 已自动注册（共 2 条路由），无需手写
go run .
```

实际响应：

```
GET  /              → {"app":"demo",...}            200   ← 生成
GET  /user          → {"action":"index"}            200   ← 生成
GET  /user/7        → {"action":"show","id":"7"}    200   ← 手写
GET  /hello/rise    → Hello, rise                   200   ← 手写
```

`route:list` 能同时看到两类路由，顺序、命名都不冲突。

---

## 七、尚未完成

| 能力 | 说明 |
|---|---|
| `rise make:model` | 生成模型 + 迁移脚本骨架 |
| `db:inspect` | 读表结构生成模型（字段缓存） |
| `rise console` | 自定义命令注册（`console/` 包） |
| 生成器自愈 | 检测 `route/web.go` 是否调用了 `RegisterControllers` |

最后一项值得补：如果用户把 `RegisterControllers(app)` 删了，生成的路由会静默失效。
计划在 `route:gen` 结束时检查一次并提示。
