# M7 · 控制台与代码生成（进行中）

> 日期：2026-12-06 · 目标：CLI 内核、脚手架、控制器/模型生成、路由生成

已完成：`rise new` / `rise run` / `rise route:list` / `rise make:controller` / **`rise route:gen`** /
**`rise db:inspect`** / **`rise make:model`**。
待完成：`rise console`（自定义命令注册）、交互式确认。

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

---

## 八、db:inspect：从现有库逆向生成模型（第二批）

### 8.1 为什么这是迁移场景的关键工具

迁移一个跑了三年的 TP 项目，最枯燥的不是改控制器，是**把 50 张表抄成 50 个结构体**。抄错一个字段类型，要等到某次查询才炸。

```bash
rise db:inspect                    # 全部表，输出 app/model
rise db:inspect post comment       # 只生成指定表
rise make:model index/Post         # 单表，输出 app/index/model
```

### 8.2 生成的不只是字段

从 `pg_catalog` 读到的东西比 `information_schema.columns` 多，于是能生成：

| 来源 | 生成物 |
|---|---|
| 主键 | `pk:"true"` |
| 可空列 | 指针类型 `*string` / `*time.Time` |
| `jsonb` / `json` | `map[string]any` + `cast:"json"` |
| `text[]` | `[]string` |
| `numeric` | `float64` + 注释「金额建议存整数分」 |
| `deleted_at` | 嵌入 `orm.SoftDeletes`，且不重复生成字段 |
| 列注释 | 字段注释 |
| 外键（本表持有） | `BelongsTo` 方法 |
| 外键（他表指向本表） | `HasMany` 方法 |
| 类型名 ≠ 表名 | `TableName()` 方法 |

实测一张 `post` + 一张 `comment`（带一条外键）的结果：

```go
type Post struct {
	orm.Base
	orm.SoftDeletes

	ID        int64     `db:"id" pk:"true"`
	Title     string    `db:"title"`
	Body      string    `db:"body"`
	Status    int       `db:"status"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

// Comments 一对多：comment.post_id → post.id。
func (m *Post) Comments() *orm.HasMany[Comment] {
	return orm.HasManyOf[Comment](m, "comments", "post_id", "id")
}
```

`Comment` 那边自动得到 `func (m *Comment) Post() *orm.BelongsTo[Post]`。**双向关联都由一条外键推出**，用户不用手写。

### 8.3 为什么可空列要用指针

数据库的 `NULL` 和 Go 的零值语义不同：

```
score INT NULL
  → 0      表示「分数是 0」
  → NULL   表示「还没评分」
```

用 `int` 就分不出来了。所以生成 `*int`。

这要求 `orm.setField` 支持指针目标（原先只处理值类型，遇到 `*string` 直接报 `cannot assign`）。补的实现是：nil 保持 nil，非 nil 时 `reflect.New` 分配再递归填充——`*time.Time`、`*bool` 都能覆盖。

**但要克制**：只给「零值有歧义」的类型加指针。`map`/`slice`/`[]byte` 的 nil 本身就表达了空，再加一层指针纯属噪音，所以它们不加。

### 8.4 表名覆盖：补上漏掉的 `TableName()`

规划里写的是「表名按类型名自动 snake_case」。真跑起来立刻撞墙：表叫 `posts`，类型叫 `Post`，`snake("Post") = "post" ≠ "posts"`——**没有任何办法指定表名**。

TP 里这是 `protected $table`，是模型最常用的配置项之一。补上接口：

```go
func (Post) TableName() string { return "posts" }
```

在 `buildMeta` 里做一次类型断言（meta 有缓存，运行期零成本）。生成器只在「类型名 snake 后与表名不一致」时才写这个方法，所以单数表名的项目看不到多余代码。

### 8.5 名字推测的边界

| 规则 | 输入 → 输出 |
|---|---|
| 单数化 | `users` → `user`，`categories` → `category`，`addresses` → `address` |
| 保护词尾 | `status` → `status`（`us` 结尾不当复数），`bus` → `bus` |
| 缩写大写 | `user_id` → `UserID`，`api_key` → `APIKey` |
| 复数化（hasMany） | `Comment` → `Comments`，`Category` → `Categories` |

单数化一定会误判（`news` → `new`）。所以：

- `TableName()` 返回的是**字面表名**，用户改类型名不影响映射，随便改。
- 生成的文件头写明「可以直接修改」，不是 `DO NOT EDIT`——模型本来就要加获取器、校验、业务方法。

### 8.6 两个必须跳过的场景

**同一目标表有多条外键**：`posts.author_id` 和 `posts.editor_id` 都指向 `users`，两个 hasMany 都想叫 `Users`。不猜，直接输出注释让用户命名：

```go
// posts 有多条外键指向 users，关联方法名需要手工指定：
//   func (m *User) Xxx() *orm.HasMany[Post] { ... }
```

**方法名撞上 `orm.Base`**：表叫 `relation`、`save`、`attr` 时不生成关联方法（否则 `Relation` 与 `Base.Relation` 冲突，用户拿到编译错误还不知道为什么）。保留名单里有 15 个名字。

### 8.7 已写文件默认跳过

```bash
$ rise db:inspect
  跳过 app/model/post.go（已存在；--force 覆盖）
```

模型是**要手改的**——加获取器、加校验、加业务方法。所以重跑时默认不覆盖，只在 `--force` 时覆盖。

这与路由生成相反（`route/gen.go` 是纯派生产物，随便覆盖）。区别在于：那个文件用户永远不改，这个文件用户一定会改。

### 8.8 踩坑：`attrelid::regnamespace` 不存在

列查询第一版这么写：

```sql
JOIN pg_namespace n ON n.oid = a.attrelid::regnamespace
```

`attrelid` 是**表**的 OID，`regnamespace` 是**命名空间**的 OID——这个 cast 不存在。有意思的是它不报错，只是查询返回 0 行，于是输出「2 张表，0 个字段」。

修法老老实实 JOIN `pg_class` 拿 `relnamespace`。教训：**SQL 里的类型转换写错了，PostgreSQL 有时会静默不返回数据**，必须验证结果非空，不能只看「没报错」。

---

## 九、console 自定义命令（第三批）

### 9.1 为什么手写而不引入 cobra

框架的直接依赖一直是三个（`pgx` / `yaml.v3` / `go-redis`）。cobra 会把依赖树撑开一大截
（`pflag`、`viper` 相关的间接依赖），而我们需要的只是「命令名 + 位置参数 + 选项」。

手写解析一共约 150 行，换来的是：依赖不变、行为完全可预测、报错信息可以自己写。

### 9.2 入口语义：有参数跑命令，无参数起服务

Go 编译成一个二进制，不像 PHP 有 `php think` 和 `public/index.php` 两个入口。
所以入口只能靠参数区分：

```go
route.Register(app)          // 先注册路由，内置 route:list 依赖它

k := console.New(app)
k.Add(cmd.Hello())

if len(os.Args) > 1 {
    os.Exit(k.Run(os.Args[1:]))   // 有参数 → 命令
}
app.Run()                          // 无参数 → HTTP 服务
```

这带来一个连带改动：**地址不再通过参数传**。原来 `go run . :9000` 把第一个参数当地址，
现在第一个参数是命令名，地址改为读配置或 `APP_ADDR` 环境变量。
`rise run :9000` 保留兼容——CLI 内部把它转成 `APP_ADDR=:9000`。

### 9.3 未声明的选项直接报错

```bash
$ go run . hello --tim 2
hello: 未知选项 --tim

用法: hello [name] [--times 3]
```

对比"静默忽略未知选项"：用户拼错 `--tim`，命令跑起来、用的是默认值，结果看起来"没生效"。
这种 bug 的排查成本远高于一行报错。

代价是命令必须用 `Flags` 声明所有选项。这是显式的代价，值得。

### 9.4 命令里的 app 访问

```go
Run: func(c *console.Context) error {
    conn, err := c.DB()          // 延迟连接，首次调用才建池
    if err != nil { return err }
    _ = c.Config().String("app.name")
    c.Log().Info("started", "n", 1)
    c.Printf("处理 %d 条\n", c.FlagInt("limit"))
    return nil
}
```

`console.Context` 与 HTTP 的 `*rise.Context` 是两个类型——命令没有请求，
但需要 DB / 配置 / 日志和参数。混成一个类型会让两边都长出用不上的方法。

### 9.5 内置命令

| 命令 | 说明 |
|---|---|
| `list` | 列出全部命令（自定义与内置分组显示） |
| `route:list` | 路由表，复用 `app.Routes()` |

内置命令和用户命令放在同一张表里，只是帮助里分组——这样"查命令"永远是一个入口，
不需要记哪些是框架自带。

`route:list` 之所以做成命令而不是 CLI 实现：它需要应用的路由已注册，
在应用进程里跑最直接（CLI 得 `go run . route:list` 转发，多一层）。

### 9.6 与 rise CLI 的关系

```
rise new / route:gen / make:controller / db:inspect    ← 开发期工具，不依赖运行中的应用
go run . <command>                                     ← 应用自己的命令
rise run <command>                                     ← 转发给应用，等价于上面
```

分工原则：**生成代码的工具归 CLI，操作数据的归应用命令**。
前者不需要数据库连接和业务代码，后者需要。
