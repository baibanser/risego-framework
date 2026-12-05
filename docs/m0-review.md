# M0 · API 形态评审记录

> 日期：2026-12-06 · 模块：`github.com/baibanser/risego-framework` · Go 1.27.4

M0 的目标不是「做出框架」，而是**在写正式代码前把 4 个核心 API 形态钉死**，避免 M1–M4 返工。本文档是验收依据：结论一旦写入「冻结契约」，后续变更必须走 ADR。

---

## 一、结论摘要

| Spike | 问题 | 结论 | 是否偏离原规划 |
|---|---|---|---|
| S1 | `orm.Model[T]` 泛型链式 + AR 是否成立 | **成立**，但 `Find()` 必须返回 `*T` | 是（§6.1 需修订） |
| S2 | `Where(any, ...any)` 能否覆盖 TP 全部日常写法 | **成立**，需新增 `db.Cond` 类型 | 是（§9.3 需补充） |
| S3 | 控制器反射注册值不值得 | **部分成立**：注册便宜，**调用贵 1000 倍** | 是（需调整默认路径） |
| S4 | 响应协商是否符合 TP 体验 | **成立**，行为与 TP 一致 | 否 |

一句话：**形态基本可用，但有三处必须改设计**——模型返回值、分组构造器、控制器调度默认路径。

---

## 二、冻结契约（M1 起不得擅改）

### 2.1 Handler 签名

```go
type Handler func(c *Context) (any, error)
```

- `any` 交给 `Negotiate`，`error` 交给统一异常处理器。
- 已验证：`return nil` → 204、`string` → `text/html`、`map/struct/slice` → JSON、`*Response` → 原样。
- 不接受 `func(c *Context)` 的裸签名作为路由 handler（控制器方法可以，由注册期适配）。

### 2.2 模型

```go
type User struct {
    orm.Base
    ID   int64  `db:"id" pk:"true"`
    Name string `db:"name"`
}

m := orm.Of[User](conn)
u, err := m.Where("id", 1).Find()   // u 是 *User，不是 User
list, err := m.Select()             // []*User
u.Name = "x"; u.Save()              // 自动 UPDATE
m.Create(&User{Name: "y"})          // 自动 INSERT + 回填主键
```

**冻结理由**：`Base` 需要持有 `owner any` 指回宿主结构体。若按值返回，调用方拿到的是副本，`Save()` 会修改堆上那份已废弃的对象——这是**静默错误**，比编译错误危险得多。

### 2.3 查询构造器

```go
db.Table(conn, "user").Where("id", 1).Order("id desc").Limit(10).ToSQL()
q.WhereGroup(func(g *db.Cond) { g.Where("a", 1).WhereOr("b", 2) })
```

- `db.Query`：**写时复制**，链式返回新对象。
- `db.Cond`：**原地追加**，仅用于 `WhereGroup` 闭包内部。

### 2.4 连接抽象

```go
type Conn interface {
    Query(ctx, sql, args...) (Rows, error)
    Exec(ctx, sql, args...) (Result, error)
}
type Rows interface {
    Columns() []string; Next() bool; Scan(dest ...any) error; Err() error; Close() error
}
```

M3 由 pgx/v5 适配这一层，`orm` 与业务代码不需要改。

---

## 三、实测数据

环境：Apple Silicon（darwin/amd64 容器），Go 1.27.4。数据来自 `go test -bench`，仅代表**相对量级**。

| 基准 | ns/op | B/op | allocs/op | 说明 |
|---|---|---|---|---|
| `DispatchDirect`（编译期直接调用） | **0.25** | 0 | 0 | 基线 |
| `DispatchReflect`（`reflect.Value.Call`） | **263** | 88 | **4** | 控制器自动路由的现实成本 |
| `MatchStatic`（4 段静态路径） | **71.7** | 0 | **0** | 达到规划目标（<100ns / 0 alloc） |
| `MatchParam`（含 1 个 `:id`） | **215** | 336 | 2 | 主要成本是路径变量 map |
| `ServeHTTP`（完整链路，含 JSON） | **1171** | 985 | 17 | 规划目标 <20 allocs，达标 |
| 控制器注册（5 个方法） | 4885 | — | — | 启动期一次性成本 |

**关键读数**：`reflect` 调用是 263ns，占单次请求总耗时（1171ns）的 **22%**。这不是可以忽略的噪音。

---

## 四、发现与处置

### F1 · `Find()` 必须返回 `*T`（已修正）

**现象**：首版写成 `Find() (T, error)`，在 `Base.owner` 绑定后返回，调用方拿到的是副本，`u.Save()` 更新的是堆上那份孤立对象，数据库里的数据没变，也没有任何报错。

**处置**：改为 `Find() (*T, error)`、`Select() ([]*T, error)`。同步修订规划 §6.1 的 API 表。

**教训**：AR 模型本质是**引用语义**，Go 的值语义与之冲突的地方必须显式选择指针，不能迁就"看起来更干净"的签名。

### F2 · 写时复制与闭包构造器天然冲突（已修正）

**现象**：`WhereGroup(func(q *Query) { q.Where("a",1) })` 生成 `WHERE ()` —— 因为 `q.Where` 返回新对象，闭包里的返回值被丢弃。

**处置**：引入 `db.Cond`。分组内部原地追加（生命周期被闭包限制，无共享风险），组外仍是写时复制。

```go
// 组内：原地，能链式写完
q.WhereGroup(func(g *db.Cond) { g.Where("a", 1).WhereOr("b", 2) })
// 组外：复制，不会污染上游
q2 := q1.Where("x", 2)
```

**这是原规划 §9.3 完全没预见的**——"写时复制"这条 ADR 需要补一句：它只适用于可共享的查询对象，不适用于闭包内的一次性构造。

### F3 · 控制器自动路由不能作为默认路径（待决策，M1 前定）

**现象**：注册期扫描很便宜（4.9µs/控制器），但运行期仍要 `reflect.Value.Call`，= 263ns + 4 次分配。

**三个选项**：

| 方案 | 运行成本 | 开发体验 | 结论 |
|---|---|---|---|
| A. 保持 `app.Controller()` 反射调度 | 263ns / 4 allocs | 一行注册，最像 TP | 保留，但**不作为主推** |
| B. 显式注册 handler 函数 | 0.25ns / 0 allocs | 每个方法多写一行 | **主推**，写进默认脚手架 |
| C. 代码生成（`rise make:controller` 产出注册函数） | 0.25ns / 0 allocs | 零额外代码 | **M7 做**，兼顾两者 |

**建议**：文档与示例以 B 为主；A 作为"快速原型/迁移期"的兼容层，并在文档标注成本；M7 用 C 让 `Controller()` 在生成模式下也变成零反射。

### F4 · 路由内核已达标，参数路由还差一步（M2 优化）

静态匹配 71.7ns / 0 alloc 达标。参数匹配 215ns / 2 allocs，成本在 `map[string]string` 的创建。

**M2 方案**：路径变量改为「定长数组 + 索引」（树节点记录 param 序号），匹配完再按需构造 map；`c.Param(name)` 直接查数组。预计降到 ~100ns / 0 alloc。

### F5 · `"user"` 是 PostgreSQL 保留字（已处理）

表名推断把 `User` 变成 `user`，恰好是 PG 的保留字。`quoteIdent` 统一加双引号解决了问题，但需要在文档与 `rise db:inspect` 中提示：**不要依赖 `user` 这类表名不加引号的写法**。

顺带验证了命名推断：`UserProfile → user_profile`、`UserID → user_id`（连续大写正确处理）。

### F6 · `Where("id", "null")` 存在歧义（已知限制）

为兼容 ThinkPHP 的 `where('name', 'null')`，单参数形式下字符串 `"null"` 会被解释为 `IS NULL`。若确实要比较字符串 `"null"`，必须用 `WhereRaw("\"name\" = $1", "null")`。

**处置**：文档标注；不为此增加配置开关（P4 原则）。

### F7 · `WhereRaw` 的占位符编号不复位（已知限制）

`WhereRaw("age > $1", 18).Where("id", 1)` 会生成两个 `$1`。M3 引入参数重编号（在 builder 阶段统一重写 `$n`）后修复。当前仅建议在独立条件中使用 Raw。

### F8 · `Save()` 是全字段更新，没有脏检查（M4 补齐）

当前 `Save()` 更新除主键外所有字段，与 TP 的"只更新变更字段"不同。影响：并发覆盖风险、无谓的 UPDATE 触发。

**M4 方案**：查询时记录 `origin` 快照，`Save` 比较差异只更新变化列。当前在文档与代码注释中明确标注。

---

## 五、对规划文档的修订清单

| 位置 | 原内容 | 修订为 |
|---|---|---|
| §6.1 | `orm.Model[User](db).Get(1)` | `orm.Of[User](conn).Where("id", 1).Find()` → `*User` |
| §9.3 | 链式写时复制 | 补充 `db.Cond` 双对象模型，说明适用边界 |
| §9.6 | `Save` 脏检查如图 | 标注 M0 未实现，M4 补齐 |
| §7.2 | `router/` + `route/` 分列 | M0 合并进根包（避免 Context 循环依赖），M2 再拆 |
| §14 M0 | 3–5 人日 | 实际约 0.5 人日（含本文档），估算偏保守 |

---

## 六、M1 输入（下一步要做什么）

M1 = 运行时内核，8–12 人日：

1. **App 生命周期**：`.env` → config → 日志 → 容器 → DB 连接池 → 路由构建 → 事件注册。
2. **配置系统**：YAML + 点语法 + env 覆盖 + `config.Unmarshal` 到结构体。
3. **容器**：`container.Register` + 泛型 `Get[T]`；包级糖 `config.Get()` 绑定默认 App。
4. **Context 补全**：Session、Cookie、文件上传、`Bind(&struct)`。
5. **异常处理器**：`exception.Handler` 接口 + 调试页（堆栈/请求/SQL）。
6. **测试基建**：`rise.Test(t)` 起隔离 App。

**M1 之前必须定的事**：F3 的方案（A/B/C 的取舍）。这决定 M2 路由层与 M7 代码生成的工作量分配。

---

## 七、M0 没做的事（避免误判）

- ❌ 没有真实数据库：`db/mock` 只回放数据、不执行 SQL。**M3 必须用 PostgreSQL 18 做集成测试**，SQL 方言问题（RETURNING、`ILIKE`、`jsonb`、`timestamptz`）尚未验证。
- ❌ 没有软删除、时间戳、获取器/修改器、7 类关联（M4）。
- ❌ 没有中间件的标准库适配（`rise.Adapt`），只有自有签名。
- ❌ 没有模板、验证器、分页、Session/Cache（M5/M6）。
- ❌ 没有并发压力测试，只有 `-race` 通过。

---

## 八、F3 决议落地（2026-12-06 追加）

**决议**：B 打底 + C 收尾，**不保留 A**。`App.Controller()` 与整套反射调度已删除。

### 8.1 落地形态

控制器方法签名收紧为一个：

```go
func (ctl *UserController) Read(c *rise.Context) (any, error)
```

方法值直接满足 `rise.Handler`，注册就是一次普通函数调用：

```go
app.Get("/user/read", ctl.Read)
```

带来的三个变化：

| 项 | 反射版（A） | 显式版（B） |
|---|---|---|
| 运行成本 | 263ns / 4 allocs | ~0.25ns / 0 alloc |
| 签名校验 | 运行期 inspect，不匹配则静默跳过 | **编译期报错** |
| 签名自由度 | 支持 4 种返回形态 | 只支持 `(any, error)` |
| 注册成本 | 4.9µs/控制器 | 0.3µs/控制器 |

**代价**：`func(c *Context) any` 这类"少写一个返回值"的写法不再支持。这是可接受的——统一签名反而让代码更一致，也让代码生成更容易。

### 8.2 新的心智负担与对策

显式注册意味着一个 20 个方法的控制器要写 20 行。这正是 C 方案（M7 代码生成）存在的理由：

- `rise make:controller index/User` 生成 `app/index/controller/user.go`
- `rise route:gen`（或 `go generate`）扫描 `app/**/controller/*.go`，产出 `app/routes_gen.go`
- 产物就是上面那种普通函数，用户不写、也不改

所以 B 是**运行时形态**，C 是**开发体验**，两者不冲突。

### 8.3 连带发现：测试助手的命名遮蔽

`risetest.App` 最初直接内嵌 `*App` 并定义 `Get(path)` 表示"发 GET 请求"，结果遮蔽了 `App.Get(path, handler)` 的注册语义，`a.Get("/x", h)` 直接编译失败。

**处置**：拆成两个角色——`a.Get(...)` 注册，`a.Client().Get(...)` 发请求。这条约束值得写进所有后续 API 设计：**同一个类型上不要同时暴露"注册"和"调用"两类同名方法**。

### 8.4 更新的基准（零反射路径）

| 基准 | ns/op | allocs/op |
|---|---|---|
| `DispatchClosure` | 0.25 | 0 |
| `DispatchMethodValue` | 1.23 | 0 |

方法值比闭包慢约 1ns（~5 倍），因为要携带 receiver，编译器内联空间更小；但相对 263ns 的反射调用已可忽略（约占单次请求 1171ns 的 0.1%）。结论：方法值注册没有实质开销，B 方案成立。
