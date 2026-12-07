# ThinkPHP 5.1 → RiseGo 迁移指南

> 面向：熟悉 TP5.1、要迁移既有项目或按 TP 心智写新项目的开发者。
> 原则：**形变必须写清楚"为什么"，否则会被当成功能缺失。**

---

## 怎么读

分三层，按需跳：

1. **第一节总览表** —— 30 秒建立预期，先看哪些能力没有。
2. **第二节逐项对照** —— 写代码时查。每条都是「TP 写法 → RiseGo 写法 → 为什么」。
3. **第三节五处思维转变** —— 通读一遍。这五处不看会反复踩，而且踩了不报错。

代码块都是**真实可编译**的，来自 `examples/blog`（一个完整的 TP 风格模块）。

---

## 一、总览：什么保留，什么变了，什么没有

| 级别 | 含义 | 数量 |
|---|---|---|
| **L0 保留** | 语义与命名 1:1，照抄即可 | 大头 |
| **L1 形变** | 心智一致，载体变（Go 语法/泛型/类型系统要求） | 主体工作量 |
| **L2 弱化** | 能力保留但体验降级，有替代写法 | 6 处，见第三节 |
| **L3 放弃** | Go 无对应物，或成本远大于收益 | 9 处，见第四节 |

**一句话结论**：路由、查询链、验证规则、目录结构、配置点语法几乎照抄；控制器、模型、关联、模板需要改写形态；门面、助手函数、注解、动态类型相关的全部放弃。

---

## 二、逐项对照

### 2.1 入口与生命周期

```php
// TP：public/index.php
require __DIR__ . '/../thinkphp/start.php';
```

```go
// RiseGo：main.go
func main() {
    app := rise.New()
    if err := app.Boot(rise.WithBasePath(".")); err != nil {
        log.Fatal(err)
    }
    defer app.Close()          // 必须：释放连接池、日志句柄

    route.Register(app)
    if err := app.Run(); err != nil {   // 端口取 config app.addr
        log.Fatal(err)
    }
}
```

| TP | RiseGo | 说明 |
|---|---|---|
| 多入口（`index.php` / `admin.php`） | 单入口 `main.go` | 模块靠路由前缀区分，见 2.2 |
| `app_debug` | `app.debug` 配置 | 生产环境配置写 true 会拒绝启动；`rise.WithDebug(true)` 可显式放行（启动 Warn 留痕） |
| `APP_ENV` | `app.env` | |
| `Config::get('app.name')` | `app.Config().String("app.name")` | |
| 应用初始化 `app_init` 钩子 | `Boot()` 内的装配步骤 | 无钩子，改为显式调用 |

**注意**：`defer app.Close()` 不是可选项。忘了它，进程退出时数据库连接和日志缓冲不会 flush。

### 2.1.1 命令行命令

```php
// TP：php think crawl:posts --limit 10
class CrawlPosts extends Command {
    protected function configure() {
        $this->setName('crawl:posts')->addOption('limit', null, Option::VALUE_OPTIONAL, '', 10);
    }
    protected function execute(Input $input, Output $output) {
        $output->writeln('ok');
    }
}
```

```go
// RiseGo：go run . crawl:posts --limit 10
func CrawlPosts() console.Command {
    return console.Command{
        Name:  "crawl:posts",
        Usage: "crawl:posts [--limit 10]",
        Flags: []console.Flag{{Name: "limit", Short: "l", Default: "10", Usage: "条数"}},
        Run: func(c *console.Context) error {
            conn, err := c.DB()
            if err != nil {
                return err
            }
            _ = conn
            c.Printf("处理 %d 条\n", c.FlagInt("limit"))
            return nil
        },
    }
}
```

在 `main.go` 里注册：

```go
k := console.New(app)
k.Add(cmd.CrawlPosts())
if len(os.Args) > 1 {
    os.Exit(k.Run(os.Args[1:]))
}
```

| TP | RiseGo | 说明 |
|---|---|---|
| `class X extends Command` | `func X() console.Command` | 无继承，函数返回结构体 |
| `$input->getArgument(0)` | `c.Arg(0)` | 越界返回空串，不 panic |
| `$input->getOption('limit')` | `c.Flag("limit")` / `FlagInt` / `FlagBool` | |
| `$output->writeln()` | `c.Printf()` / `Println()` | |
| `php think` | `go run .`（无参数则起服务） | 单二进制，靠参数区分 |
| `php think list` | `go run . list` | |
| 命令目录 `command/` | `app/cmd/` | 在 `main.go` 显式注册 |

**两处需要改变习惯**：

1. **没有"只跑命令"的入口**。Go 只有一个二进制，所以不带参数就是起 HTTP 服务。
   要让命令在后台跑（cron），用 `go build` 出来的二进制 + `./app crawl:posts`。
2. **选项必须声明**。`--limt`（拼错）会直接报错，不像 TP 那样静默忽略——这是有意的。

---

### 2.2 路由

```php
// TP：route/route.php
Route::get('user/:id', 'index/User/read');
Route::group('admin', function () {
    Route::get('user', 'admin/User/index');
});
```

```go
// RiseGo：route/web.go
func Register(app *rise.App) {
    app.Get("/user/:id", ctl.Read).Name("user.read")

    app.Group("/admin", func(g *rise.Group) {
        g.Get("/user", adminCtl.Index).Name("admin.user.index")
    })
}
```

| TP | RiseGo | 级别 |
|---|---|---|
| `Route::rule()` 全方法 | `app.Any(path, h)` | L0 |
| 路由分组 + 闭包 | `app.Group(prefix, func(g *rise.Group))` | L0 |
| `Route::miss()` | `app.Miss(h)` | L0 |
| 路由到控制器方法 `'index/User/read'` | 方法值 `ctl.Read` | **L1** |
| 注解路由 `@route` | 无，改显式注册 | **L3** |
| `Route::controller()` 批量 | `rise route:gen` 代码生成 | L1 |
| 路由缓存 `route_check_cache` | 无（匹配已是 71ns/0 alloc） | **L3** |

**为什么路由到方法要写成方法值**：字符串 `'index/User/read'` 只能反射调用（实测 263ns + 4 次分配），而且**控制器不存在、方法签名不对，都只能在运行期发现**。方法值 `ctl.Read` 签名不符编译期就报错，调度 1.23ns。

代价是一个控制器有多少方法就要写多少行。这正是 `rise route:gen` 存在的理由：

```bash
rise new demo                        # 自动生成 route/gen.go
rise make:controller index/User      # 生成控制器 + 自动注册
rise route:gen                       # 改完代码后重新扫描
```

生成器只处理「方法名即路径」的约定。带参数的路由无法推断，在方法注释里标 `// rise:ignore`，由 `route/web.go` 手写接管：

```go
// Show 详情。
// rise:ignore  ← 需要路径参数，手工注册
func (c *User) Show(ctx *rise.Context) (any, error)
```

**URL 反查**：

```php
{:url('user/read', ['id' => 7])}
{:url('index.user.show', ['id' => 7])}   // 命名路由写法（TP 5.1 也支持）
```
```go
// 点分路由名（推荐，生成侧严格：缺参数返回空串）
url := app.URL("user.read", map[string]any{"id": 7})   // /user/7

// 斜杠模块寻址（迁移兼容，与 TP 的 Url::parseUrl 同为生成侧宽松）
url := app.URL("user/read")                            // /user/read
url := app.URL("index/user/read")                      // /index/user/read
url := app.URL("user")                                 // /user（控制器根）
url := app.URL("user/read", map[string]any{"id": 7})   // /index/user/read/id/7
```

命名路由的多余参数自动拼成查询串，缺必填参数返回空串（不拼半个地址）。

模块寻址的差异（有意，与 TP 不同处）：

- **生成侧宽松**：不校验目标 action 是否已注册，无效地址在请求期 404
  （TP 语义一致——TP 也是生成后再 404）
- 带参数时补默认模块前缀（如 `/index/user/read/id/7`）：pathinfo 参数
  依赖多模块解析注入，首段必须是模块
- 参数值含 `/` 时改走查询串（pathinfo 单段无法往返）
- 不追加伪静态后缀（请求侧对有无后缀等价）

---

### 2.3 控制器

```php
// TP
namespace app\index\controller;
class User extends Controller {
    public function read($id) {
        return json(['id' => $id]);
    }
}
```

```go
// RiseGo：app/index/controller/user.go
package controller

type User struct {
    // 只放依赖，不放请求状态
}

func NewUser() *User { return &User{} }

func (c *User) Read(ctx *rise.Context) (any, error) {
    return map[string]any{"id": ctx.Param("id")}, nil
}
```

| TP | RiseGo | 级别 |
|---|---|---|
| 继承 `Controller` | 普通结构体，无需继承 | L1 |
| 方法参数自动注入 `read($id)` | `ctx.Param("id")` | **L1** |
| `$this->request` | `ctx *rise.Context` | L1 |
| 返回值自动判断 JSON/HTML | `return any` → 按类型协商 | L0 |
| `$this->error()` / `success()` | `rise.Abort(422, "msg")` / `return map[...]` | L1 |
| `beforeActionList` | 中间件 | L2 |
| 每请求实例化 | **单实例**（Boot 时创建） | **L1** |
| 空控制器 `Error` | `app.Miss(h)` | L1 |

**签名只有一个**：

```go
func (ctx *rise.Context) (any, error)
```

不再支持「只返回 `any`」或「无返回」的变体。统一签名让代码生成简单，也让风格一致——签名不符编译期直接报错。

**控制器是单实例**，请求状态放 `*Context`，不要放结构体字段：

```go
type User struct {
    // ✗ 绝对不要：currentUserID int   ← 并发请求会互相覆盖
}
```

---

### 2.4 请求

```php
// TP
$request->param('name');
$request->get('page');
$request->post('title');
$request->file('avatar');
$request->isPost();
```

```go
// RiseGo
ctx.Input("name")              // 合并 param/get/post
ctx.Query("page")
ctx.Post("title")
ctx.File("avatar")             // *upload.File, error
ctx.IsPost()
ctx.InputInt("id")             // 类型化取值
ctx.All()                      // map[string]any，对应 $request->param()
```

| TP | RiseGo | 级别 |
|---|---|---|
| `input('name')` 全局助手 | `ctx.Input("name")` | L1 |
| `$request->param()` | `ctx.All()` | L0 |
| 参数绑定 `$request->param()` 到模型 | `ctx.Bind(&req)` | L1 |
| 表单令牌 `token()` | 未实现 | L3 |
| `$request->ip()` | `ctx.IP()` | L0 |

**参数绑定**：

```go
type CreateUser struct {
    Name  string   `form:"name" json:"name"`
    Age   int      `form:"age"`
    Tags  []string `form:"tags"`
}

var req CreateUser
if err := ctx.Bind(&req); err != nil {
    return nil, rise.Abort(422, err.Error())
}
```

tag 写 `form`/`json`，找不到时自动回退到字段名的 snake_case（`UserName` → `user_name`）。类型转换失败会带字段名报错，不会静默给零值。

---

### 2.5 响应与视图

```php
// TP
return json($data);
return $this->fetch('index/index', ['list' => $list]);
return redirect('/login');
```

```go
// RiseGo
return data, nil                                  // any → 自动 JSON
return ctx.View("index/index", map[string]any{"list": list})
return ctx.Redirect("/login"), nil
return ctx.JSON(data, 422), nil                   // 需要指定状态码时才用
```

| TP | RiseGo | 级别 |
|---|---|---|
| `json($data)` | `return data, nil` | L0 |
| `$this->fetch($tpl, $vars)` | `ctx.View(name, data)` | **L1**（名字变了） |
| `$this->assign('k', $v)` | 直接写进 map 传参 | L1 |
| `$this->display()` 直接输出 | 同 `View` | L0 |
| `redirect()` | `ctx.Redirect(url), nil` | L0 |
| 纯文本响应 | `ctx.Text(s), nil` | L1 |
| 视图过滤 `$this->filter()` | 无（在控制器处理） | L2 |

**`assign` 为什么不做**：TP 里 assign 把数据散在控制器各处，读模板的人不知道数据从哪来。Go 的写法是一处传完：

```go
return ctx.View("user/index", map[string]any{
    "list": list,
    "page": page,
    "kw":   ctx.Query("kw"),
})
```

数据来源一眼可见，也少一个 Context 字段。

**`fetch` → `View` 的理由**：Go 里 `View` 与 `app.View()` 一致，而 `Fetch` 在 Go 语境里没有语义基础。这是 L1 级命名差异，不在功能上打折扣。

---

### 2.6 数据库查询

```php
Db::table('user')->where('status', 1)->order('id desc')->limit(10)->select();
```

```go
conn, err := ctx.DB()
rows, err := db.Table(conn, "user").Where("status", 1).Order("id desc").Limit(10).Select()
```

> **排序字段不是值参数**：`Order` 收的是 SQL 片段（允许 `count(*) desc` 这类表达式），
> 会直接拼进 SQL，不走占位符绑定。TP 里常见的 `order($request->param('sort'))`
> 迁过来必须先映射白名单，或直接用 `OrderSafe`——它只接受 `col` / `tbl.col` 与
> asc/desc，非法输入在执行时报错，不会悄悄拼进去。

**查询链几乎照抄**——这是 L0 最大的一块：

| TP | RiseGo |
|---|---|
| `where('a', 1)` | `Where("a", 1)` |
| `where('a', '>', 1)` | `Where("a", ">", 1)` |
| `whereOr()` | `WhereOr()` |
| `whereIn('id', [1,2])` | `WhereIn("id", []any{1, 2})` |
| `whereBetween()` | `WhereBetween()` |
| `whereNull()` / `whereNotNull()` | `WhereNull()` / `WhereNotNull()` |
| `whereTime('created_at', 'today')` | `WhereTime("created_at", "today")` |
| `whereRaw()` | `WhereRaw()` |
| `whereXor()` | `WhereXor()`（PG 无语句级 XOR 关键字，自动展开为布尔等价式） |
| `where('score', 'exp', Db::raw('score + 1'))` | `WhereRaw("score = score + 1")`（**刻意不收录 `exp`**：表达式字符串绕过参数绑定，`WhereRaw` 语义更明确；运算符别名表里也没有 `exp`，传了会在执行时报错而不是静默丢条件） |
| `whereColumn('a', 'op', 'b')` | `WhereColumn("a", "op", "b")`——op 走白名单（基础比较、LIKE 族、PG 的 `@>`/`<@`/`&&`/`~` 族/`@@`/`%`/`OVERLAPS`/`IS [NOT] DISTINCT FROM` 等，完整清单见 `db` 包文档）；不在白名单的自定义操作符用 `WhereColumnRaw`（可信输入，严禁来自用户数据） |
| 闭包分组 | `WhereGroup(func(c *db.Cond) { ... })` |
| `field('id,name')` | `Field("id", "name")` |
| `order('id desc')` | `Order("id desc")` |
| `limit(10)` / `limit(10,20)` | `Limit(10)` / `Limit(10, 20)` |
| `find()` / `select()` | `Find()` / `Select()` |
| `value('name')` | `Value("name")` |
| `count()` | `Count()` |
| `insert()` / `update()` / `delete()` | `Insert()` / `Update()` / `Delete()` |
| `insertGetId()` | `InsertGetID(data, "id")` |

**差异点**：

1. **连接是第一参数**。没有全局 `Db::` 门面，因为静态全局状态在 Go 里无法测试、也无法多库。
2. `Select()` 返回 `[]map[string]any`，要结构体请用模型。
3. 字段名里的引号由方言层加，**不要自己写** `` `id` `` 或 `"id"`。

**裸 SQL 与单行结果**：

```go
var n int64
err := conn.QueryRow(ctx, "SELECT count(*) FROM post").Scan(&n)

rows, err := conn.Query(ctx, "SELECT id, title FROM post WHERE status = $1", 1)
defer rows.Close()
for rows.Next() { /* rows.Scan(&id, &title) */ }
```

`QueryRow` 的语义与 `database/sql` 一致：错误推迟到 `Scan` 才返回。**PostgreSQL 没有 `LastInsertID`**，取自增主键必须 `INSERT ... RETURNING id`——框架的 `InsertGetID` 内部就是这么做的。

**方言层**：构造器层支持双方言 SQL 生成（见下表）；但运行时执行层（`App.DB`、事务、连接池）仅接入 PostgreSQL，MySQL 方言未经真实库验证，不能通过配置切换。

| | PostgreSQL | MySQL |
|---|---|---|
| 标识符 | `"user"` | `` `user` `` |
| 占位符 | `$1` | `?` |
| 分页 | `LIMIT 10 OFFSET 20` | `LIMIT 20, 10` |
| 取主键 | `RETURNING` | `LastInsertID()` |

PostgreSQL 已在真实库验证；MySQL 只有 SQL 字符串测试，**未上过真实库**。

---

### 2.7 模型

```php
// TP
class User extends Model {
    protected $table = 'user';
    protected $autoWriteTimestamp = true;
}
User::get(1);
$user->name = 'x';
$user->save();
```

```go
// RiseGo：app/index/model/user.go
type User struct {
    orm.Base
    orm.SoftDeletes

    ID        int64     `db:"id" pk:"true"`
    Name      string    `db:"name"`
    Status    int       `db:"status"`
    CreatedAt time.Time `db:"created_at"`
    UpdatedAt time.Time `db:"updated_at"`
}
```

```go
u, err := orm.Of[User](conn).Find()          // 需要 Where
u.Name = "x"
err = u.Save()                               // 只更新变化列
```

| TP | RiseGo | 级别 |
|---|---|---|
| `class User extends Model` | 结构体 + 嵌入 `orm.Base` | L1 |
| `protected $table` | 默认类型名 snake_case；不一致时 `TableName() string` | L1 |
| `protected $pk` | tag `pk:"true"` | L1 |
| `User::get(1)` | `orm.Of[User](conn).Where("id", 1).Find()` | L1（泛型替代静态） |
| `User::all()` | `orm.Of[User](conn).Select()` | L1 |
| `$user->save()` | `u.Save()` | L0 |
| `$user->delete()` | `u.Delete()` | L0 |
| `User::create($data)` | `m.Create(&u)` 或 `u.Save()` | L0 |
| 自动时间戳 | 字段名 `CreatedAt`/`UpdatedAt` + `time.Time` 自动识别 | L0 |
| 软删除 `use SoftDelete` | 嵌入 `orm.SoftDeletes` | L0 |
| `onlyTrashed()` / `withTrashed()` | 同名方法 | L0 |
| `$model->restore()` | `u.Restore()` | L0 |
| 类型转换 `$type` | tag `cast:"json,array,timestamp,bool"` | L0 |
| 获取器 `getNicknameAttr` | `GetNicknameAttr(v any) any` + **`u.Attr("nickname")`** | **L2** |
| 虚拟属性 `getStatusTextAttr` | 同名约定方法，自动进 `ToMap()` | **L2** |
| 修改器 `setPasswordAttr` | `SetPasswordAttr(v any) any` + **`u.SetAttr("password", v)`** | **L2** |
| `$model->hidden(['pwd'])` | `.Hidden("pwd")` 链式 | L0 |
| `$model->visible([...])` | `.Visible(...)` | L0 |
| `$model->append([...])` | `.Append(...)` | L0 |
| `$model->toArray()` | `u.ToMap()` | L1（名字变了） |
| 模型事件 `beforeInsert` | `BeforeInsert() error` 接口 | L0 |
| 查询范围 `scope` | `.Scope("a,b")` / `.ScopeArgs("a", 7)` | L0（立即执行，需接住返回值） |
| `Route::resource` | `app.Resource("/blog", rise.Resource{...})` | L0（七动作显式列出） |
| 数据完成 `$auto` | 未实现（用 `BeforeWrite`） | L2 |

**`User::get(1)` 为什么变长**：Go 没有静态方法。`orm.Of[User](conn)` 返回一个绑定了表和连接的句柄，后面接查询链。好处是一个函数里可以同时操作多个库、多个事务，测试时换 mock 连接即可。

**获取器/修改器为什么必须显式调用**：见第三节第 1 条，这是整份文档最需要注意的一处。

**虚拟字段（没有对应列的获取器）**：

```go
// status_text 没有对应的表字段
func (p *Post) GetStatusTextAttr(any) any {
    if p.Status == 1 { return "已发布" }   // ← 从接收者读其他字段
    return "草稿"
}
```

两个必须知道的约定：

1. `ToMap()` 会自动输出虚拟字段（与 TP 的 `toArray()` 一致），模板里 `{$vo.status_text}` 直接可用。
2. **入参是 `nil`** —— 虚拟字段没有列值可传。要读其他字段就从接收者取（TP 的 `$data` 参数在 Go 里就是「方法接收者」）。

---

### 2.7.1 最省力的一步：先让工具写模型

迁移一个跑了三年的库，最枯燥的是把 50 张表抄成 50 个结构体。抄错一个类型，要等某次查询才炸。

```bash
rise db:inspect                  # 全部表 → app/model
rise db:inspect post comment     # 只生成指定表
rise make:model index/Post       # 单表 → app/index/model
```

生成的不只是字段：

| 从库里读到的 | 生成物 |
|---|---|
| 主键 | `pk:"true"` |
| 可空列 | `*string` / `*int` / `*time.Time`（NULL 与零值语义不同） |
| `jsonb` | `map[string]any` + `cast:"json"` |
| `text[]` | `[]string` |
| `deleted_at` | 嵌入 `orm.SoftDeletes`，不重复生成字段 |
| 列注释 | 字段注释 |
| 外键（本表持有） | `BelongsTo` 方法 |
| 外键（他表指向本表） | `HasMany` 方法 |
| 类型名 ≠ 表名 | `TableName()` 方法 |

一条外键能推出**双向**关联，所以 `Post.Comments()` 和 `Comment.Post()` 都不用写。

已存在的文件默认跳过（模型是要手改的：加获取器、加校验、加业务方法），`--force` 才覆盖。

生成后仍需 `go build ./...` 过一遍——`numeric`、未知类型这类会带注释提示手工调整。

### 2.8 关联

```php
// TP
class User extends Model {
    public function posts() {
        return $this->hasMany('Post', 'user_id', 'id');
    }
}
$user->posts;                       // 惰性加载
User::with('posts')->select();      // 预载
```

```go
// RiseGo：模型上声明
func (u *User) Posts() *orm.HasMany[Post] {
    return orm.HasManyOf[Post](u, "posts", "user_id", "id")
}

// 用法
posts, err := user.Posts().Get()                          // 惰性
users, err := orm.Of[User](conn).With("posts").Select()   // 预载
v, ok := users[0].Relation("posts")                       // 读缓存
```

| TP | RiseGo | 级别 |
|---|---|---|
| `hasOne` | `orm.HasOneOf[T](owner, name, fk, lk)` | L1 |
| `hasMany` | `orm.HasManyOf[T](owner, name, fk, lk)` | L1 |
| `belongsTo` | `orm.BelongsToOf[T](owner, name, fk, lk)` | L1 |
| `belongsToMany` | `orm.BelongsToManyOf[T](owner, name, pivot, local, foreign)` | L1 |
| `hasManyThrough` | `orm.HasManyThroughOf[T](owner, name, through, localKey, fk)` | L1 |
| `morphOne` | `orm.MorphOneOf[T](owner, name, morphName)` | L1 |
| `morphMany` | `orm.MorphManyOf[T](owner, name, morphName)` | L1 |
| `morphTo` | **不提供** | **L3** |
| `$user->posts` | `user.Posts().Get()` | **L1** |
| `with('posts')` | `.With("posts")` | L0 |
| `with('posts.comments')` | `.With("posts.comments")` | L0 |
| `withCount('posts')` | `.WithCount("posts")` → `u.RelationCount("posts")` | L0 |
| `withSum('orders','amount')` | `.WithSum("orders","amount")` → `u.RelationSum("orders","amount")` | L0 |
| `withMax/withMin/withAvg` | 同名 `WithMax`/`WithMin`/`WithAvg` | L0 |
| `$user->posts->count()` | `len(posts)` | L1 |

**关联统计不要预载**：列表页要「几单、共多少钱」时，`With("orders")` 会把全部订单
读进内存只为求一个和。`WithCount`/`WithSum` 只回传聚合值：

```go
orm.Of[User](conn).
    WithCount("orders").
    WithSum("orders", "amount").
    Paginate(1, 15)      // 15 个用户仍是 2 次查询，但传输量差一个数量级
```

`ToMap()` 输出键名与 TP 一致：`orders_count` / `orders_sum_amount`。

注意 `RelationSum` 返回 `float64`，适合展示与排序，**不适合记账**——
需要分毫不差请存整数分或用 decimal。

**关联名必须显式传**（`"posts"`）：Go 拿不到「调用时的方法名字符串」。显式传还有好处——缓存键、`With` 匹配、错误信息都依赖它。

**预载是查 2 次还是 N+1，答案是确定的**：

| 方式 | 3 用户 + 4 帖子 | 查询次数 |
|---|---|---|
| `With("posts")` | 一次 IN + 分桶 | 2 |
| 循环 `u.Posts().Get()` | 每用户一次 | 4 |

嵌套 `With("posts.comments")` 是每层一次 IN，3 层共 3 次。这些次数在测试里用 `countingConn` 断言了，不是"应该更快"。

---

### 2.9 验证

```php
// TP
$validate = new Validate([
    'name'  => 'require|max:25',
    'email' => 'email',
]);
if (!$validate->check($data)) {
    return $this->error($validate->getError());
}
```

```go
// RiseGo
v := validate.New(map[string]any{
    "name":  "require|max:25",
    "email": "email",
}).Label("name", "用户名").Label("email", "邮箱")

if err := v.Check(ctx.All()); err != nil {
    return nil, rise.Abort(422, err.Error())
}
```

**规则字符串照抄**，30 条规则覆盖了常用全部。三个必须知道的点：

1. **含 `|` 的正则要用切片**：`map[string]any{"code": []string{"regex:^a|b$"}}`。否则 `|` 被当规则分隔符。
2. **空值跳过非 require 规则**（与 TP 一致）。可选字段留空不会被 `email` 误判。
3. **校验顺序是字段名的字典序**，不是声明顺序——因为 `Rules` 是 map。要固定顺序用场景：

```go
v.Scene("create", "name", "email")   // 切片，顺序稳定
v.Check(data, "create")
```

`max`/`min` 对数字比数值大小，对字符串比**字符数**（中文算一个，不按字节）。

---

### 2.10 缓存与会话

```php
Cache::set('k', $v, 3600);
Session::set('uid', 1);
```

```go
ctx.Cache().Set(ctx.Context(), "k", v, time.Hour)

s := ctx.Session()
s.Set("uid", 1)
```

| TP | RiseGo | 级别 |
|---|---|---|
| `Cache::get/set/delete` | `cache.Get/Set/Delete` 包级，或 `ctx.Cache()` | L0 |
| `Cache::remember` | `cache.Remember(ctx, key, ttl, fn)` | L0 |
| `Cache::inc` | `.Increment(ctx, key, n)` | L0 |
| 缓存标签 `Cache::tag()` | 未实现 | L2 |
| `Session::set/get/delete` | `s.Set/Get/Delete` | L0 |
| `Session::flash` | 未实现 | L2 |
| session 驱动切换 | 改 `config/session.yaml` 一个字段 | L0 |

会话在响应写出前**自动落盘并同步 Cookie**，不需要手动 save。`Destroy()` 同时删服务端数据和下发失效 Cookie。

---

### 2.11 模板

```html
<!-- TP 模板，一字不改 -->
{extend name="layout/base" /}
{block name="content"}
<h1>{$title}</h1>
{volist name="list" id="vo"}
  <li>{$i}. {$vo.name}</li>
{/volist}
{if condition="$count gt 0"}共 {$count} 条{else/}暂无数据{/if}
{/block}
```

```go
return ctx.View("index/index", map[string]any{
    "title": "列表",
    "list":  list,
    "count": len(list),
})
```

已支持：变量（嵌套/索引）、过滤器链、函数调用、`volist`（序号从 1）、`foreach`、
`if`/`elseif`/`else`（中缀条件）、`eq`/`neq`/`gt`/`lt`/`egt`/`elt`、`empty`/`notempty`、
**`switch`/`case`/`default`**、**`for`**、`include`、`literal`、注释、`extend`/`block` 布局继承。

未支持：`{php}`（模板里执行任意代码是安全隐患）、`{assign}`（数据在控制器准备）、自定义标签注册。

**唯一必改的地方：转义默认值反了。**

| | ThinkPHP | RiseGo |
|---|---|---|
| `{$var}` | **不转义** | **转义** |
| 输出原始 HTML | 直接写 | `{$var\|raw}` |

TP 的默认不转义是 XSS 的主要来源。这里跟随 Go 安全默认。迁移时**所有富文本字段要加 `|raw`**，否则页面会显示成转义后的源码（`&lt;p&gt;` 这种）。

实现方式是编译成 `html/template`，不是自建渲染引擎——自动转义、嵌套模板、上下文感知转义都是现成且经过十年检验的。

### 什么会被转义，什么不会

| 值 | 是否转义 | 说明 |
|---|---|---|
| `string` | ✅ 转义 | 默认行为，包括从 map/结构体取出的字符串 |
| `template.HTML` | ❌ 不转义 | 类型本身表明"已是可信 HTML" |
| `{$var\|raw}` | ❌ 不转义 | 显式标记，慎用（用户输入不能这么写） |

框架里「已经构造好的 HTML」都用 `template.HTML` 标记：`ctx.View()` 的返回值、`page.HTML()`。
模型字段和 `Attr()` 返回的是普通值，该转义就转义——这是对的，它们来自数据库，不应该被信任。

所以这两个写法**都对**：

```html
{$page.HTML}        <!-- 不转义：返回 template.HTML -->
{$post.body|raw}    <!-- 不转义：字符串显式标记 -->
```

而 `{$post.body}`（不加 `raw`）会被转义。这条曾经踩过：`Page.HTML()` 一开始返回 `string`，模板里输出成了 `&lt;ul class=&#34;pagination&#34;&gt;` 源码。测试只断言了 `strings.Contains(body, "pagination")`，转义后仍包含这个词，所以没抓到——**断言 HTML 时要断言真实的标签，不是关键词**。

---

## 三、五处"必须改变思维方式"的地方

这五条是 L2 形变的核心。共同特点：**代码能编译、能跑，但行为和你预期的不一样，且不报错。**

### 1. 获取器不会在字段直读时触发

```php
$user->nickname;                 // TP：触发 getNicknameAttr
```

```go
u.Nickname                       // Go：原始值，不触发
u.Attr("nickname")               // ← 必须显式调用
u.ToMap()["nickname"]            // JSON 输出时自动套用
```

**为什么**：Go 不允许拦截字段访问。没有 `__get`，也没有等价的语法设施。

**影响面**：所有依赖获取器做展示转换的地方（时间格式化、状态文字、脱敏）。写成 `ToMap()` 输出就不受影响；如果代码里直接读字段再拼字符串，会拿到原始值。

**同类**：修改器只能在 `SetAttr` 时生效，`u.Password = x` 不会触发。

### 2. 关联不会自动加载

```php
foreach ($users as $u) { echo $u->posts[0]->title; }   // TP：惰性加载，N+1
```

```go
// Go：必须显式预载，否则拿到 nil
users, _ := orm.Of[User](conn).With("posts").Select()
for _, u := range users {
    v, ok := u.Relation("posts")
    if !ok { continue }
    posts := v.([]*Post)
}
```

**为什么**：Go 没有魔术方法，字段访问无法触发查询。

**好处**：N+1 从"隐蔽的性能问题"变成"编译期就看得见的 nil"。TP 项目里那种上线才发现列表页查了 200 次数据库的问题，在这里不会发生——因为不写 `With` 就没有数据。

### 3. 请求上下文是显式参数，不是 `$this`

```php
$this->request->param('id');
$this->assign('list', $list);
```

```go
func (c *User) Index(ctx *rise.Context) (any, error) {
    id := ctx.Param("id")
    return ctx.View("user/index", map[string]any{"list": list})
}
```

**为什么**：Go 没有 `$this` 隐式绑定。控制器是单实例（性能考虑），请求状态必须走 `*Context`。

**硬约束**：控制器结构体里**不能存请求状态**。存了就是并发 bug，而且 `-race` 不一定能抓到（取决于访问时序）。

### 4. 写时复制，不是引用修改

```php
$q = Db::table('user')->where('a', 1);
$q2 = $q->where('b', 2);      // TP：$q 也被改了（对象引用）
```

```go
q := db.Table(conn, "user").Where("a", 1)
q2 := q.Where("b", 2)          // Go：q 不变，q2 是新查询
```

**为什么**：查询构造器每次链式调用返回副本。这样并发安全，也不会出现"复用一个基础查询结果越拼越长"的经典 bug。

**代价**：每步约 64B 分配。基准守住 < 20 allocs/请求。

**如果你确实要共享基础条件**，显式复用：

```go
base := func() *db.Query {
    return db.Table(conn, "post").Where("status", 1)
}
a, _ := base().Where("type", "news").Select()
b, _ := base().Where("type", "blog").Select()
```

### 5. 没有全局门面

```php
Config::get('app.name');
Db::table('user');
Cache::get('k');
Log::error('x');
```

```go
ctx.Config().String("app.name")
ctx.DB()                              // 然后传给 db/or/orm
ctx.Cache().Get(ctx.Context(), "k")
ctx.Log().Error("x")
```

**为什么**：Go 的包级全局状态无法隔离测试，也无法同时操作多个库（多租户、读写分离、分库）。`ctx.DB()` 显式传递让依赖关系可见，测试时换成 mock 连接即可。

**例外**：确实有包级函数（`cache.Get`、`log.Error`），但它们背后是一个可替换的默认实例，`app.Boot()` 时注入。测试里用 `risetest.New(t)` 得到隔离实例。

---

## 四、不提供的能力（L3）

每一项都要有"为什么不需要"，否则会被当成缺失。

| TP 能力 | 为什么不做 |
|---|---|
| **门面 Facade**（`Cache::`、`Db::`） | 静态全局状态无法测试、无法多库。改用 `ctx.Xxx()` 显式取。 |
| **助手函数**（`input()`、`cache()`、`config()`） | 同上；且 Go 的包级函数已经够短（`cache.Get`）。 |
| **自动加载**（`Loader::autoload`） | 编译型语言不需要。import 就是。 |
| **注解路由**（`@route`） | Go 无注解语法。改显式注册 + 代码生成，好处是编译期校验。 |
| **`class_suffix` / 命名空间映射** | Go 的 import 路径就是包路径，没有映射层可配。 |
| **`{php}` 模板标签** | 模板里执行任意代码是安全隐患。逻辑放控制器。 |
| **路由缓存**（`route_check_cache`） | 路由匹配已是 71ns / 0 分配，缓存只会增加失效复杂度。 |
| **动态属性**（`$model->foo = 1`） | Go 结构体字段编译期固定。需要动态字段用 `map` 或 JSON 列。 |
| **分布式数据库 / 分库分表** | v1 只做单库 + 连接池。分片是另一个量级的问题，强行抽象会伤害简单场景。 |

---

## 五、迁移检查清单

按顺序过，能覆盖 90% 的坑。

**第一步：结构**

- [ ] 多入口合并为单 `main.go`，模块改为路由前缀
- [ ] `config/*.php` → `config/*.yaml`（点语法一致，数组变 YAML 层级）
- [ ] `route/route.php` → `route/web.go`（显式注册）
- [ ] `app/*/controller/*.php` → `app/*/controller/*.go`（结构体 + 方法值）

**第二步：代码**

- [ ] `$this->request->param()` → `ctx.Input()` / `ctx.All()`
- [ ] `$this->fetch($t, $v)` → `ctx.View(t, v)`，`assign` 全部并入 map
- [ ] `$validate->check()` → `v.Check()`，注意 **map 顺序**（要固定就加 `Scene`）
- [ ] `Db::` / `Model::` 静态调用 → `db.Table(conn, ...)` / `orm.Of[T](conn)`
- [ ] **先跑 `rise db:inspect` 生成模型骨架**，再在上面加获取器/校验（比手抄 50 张表快一个量级）
- [ ] `$user->posts` → `With("posts")` + `Relation("posts")`
- [ ] 获取器相关读取 → `Attr("xxx")` 或 `ToMap()`

**第三步：模板**

- [ ] **所有富文本输出加 `|raw`**（转义默认值反了）
- [ ] `{php}` 改写为控制器逻辑（`{switch}` / `{for}` 已直接支持，不用改）
- [ ] 检查 CSS/JS 里的 `{...}` 不会被误解析（只认已知标签名，应该安全，但内联脚本要过一眼）

**第四步：验证**

- [ ] `go build ./...` 干净
- [ ] `go test -race ./...` 干净
- [ ] 每个列表页确认查询次数（`With` 是否用上）
- [ ] 登录流程走一遍（会话 Cookie 的 `HttpOnly`、`Secure` 配置）
- [ ] 生产环境 `app.debug: false`，确认错误页返回 JSON 而不是堆栈页

---

## 六、常见编译错误速查

| 错误 | 原因 | 修法 |
|---|---|---|
| `cannot use ctl.Read (value of type func(*rise.Context) (any, error)) as rise.Handler` | 签名不符 | 检查参数与返回值是否完全一致 |
| `declared and not used: posts` | 关联 `Get()` 返回两值 | `posts, err := ...` 或 `posts, _ := ...` |
| `invalid operation: u.Nickname (variable of type User) is not a struct` | 忘了 `orm.Of[T]` 或 `Find()` 返回 `*T` | `Find()` 返回 `*T`，用 `u := ...` 不要 `&u` |
| `undefined: orm.Of` | 缺 import | `"github.com/baibanser/risego-framework/orm"` |
| 生成的路由 404 | `route/web.go` 里删了 `RegisterControllers(app)` | 加回来，或跑 `rise route:gen` 看提示 |
| 模板输出 `&lt;p&gt;` | 富文本用了 `{$html}` 没加 `|raw` | `{$html\|raw}` |
| 查询打到了错误的表 | 类型名 snake 后与表名不一致 | 加 `func (Post) TableName() string { return "posts" }` |
| 模板变量输出空 | `volist` 里用了根数据路径 | 检查变量名与 `id` 是否一致 |

---

## 附：完整样例

`examples/blog` 是一个 TP 风格的博客模块，包含：

- 控制器：列表（分页 + 搜索）、详情（预载评论）、创建（绑定 + 验证 + 清缓存）、软删除
- 模型：`Post`（软删除 + 时间戳 + 获取器 + 关联）、`Comment`（从属关联）
- 关联：`Post.Comments`（一对多）、`Comment.Post`（从属）
- 模板：`extend`/`block` 布局、`volist`、`notempty`、`if`、`|date`、`|raw`、分页条
- 缓存：`Remember` 缓存文章总数，写入/删除时失效

实测通过的路径：列表 → 搜索 → 翻页 → 详情 → 表单 → 校验失败（422）→ 创建成功（302）→ 软删除 → 详情 404。

```bash
cd examples/blog
go run . :8000
```

这份代码同时是迁移的"标准答案"——对着它改，比对着文档改快。
