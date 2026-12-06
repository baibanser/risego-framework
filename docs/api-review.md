# API 冻结审查（v0.1.0 前）

> 目的：在写文档站之前，把公开 API 里「先这么写，以后再说」的形状处理掉。
> 顺序很重要——**文档写完之后再改 API，成本是文档 + 已迁移的用户代码。**

## 一、审查范围

| 纳入 | 排除 |
|---|---|
| 19 个公开包，约 500 个导出符号 | `internal/`（不受兼容承诺约束） |
| 面向用户的主路径 API | `spikes/`（M0 遗留验证程序）、`examples/`（示例） |

## 二、审查方法

不看「好不好看」，只看两类问题：

1. **同名不同义**——同一个名字在两个地方做不同的事。用户按名字猜行为必然出错，而且编译不报错。
2. **假信号**——签名里承诺了实际不会发生的失败（永远 nil 的 error），会诱导用户写无意义的错误处理。

其余（命名不够优雅、参数顺序不理想）只要能读懂就不动。**API 的稳定性比它的美感值钱。**

---

## 三、已修改

### 1. 删除 `Model.Update(ptr)` / `Model.Delete(ptr)`

**问题**：与实例方法同名不同义，而且差得很远。

```go
u.Save()              // 脏检查 + 时间戳 + 事件 + 软删除
m.Update(&u)          // 全字段覆盖 + 无事件 + 无软删除

u.Delete()            // 软删除 + 事件
m.Delete(&u)          // 物理删除 + 无事件
```

用户在 `orm.Of[User](conn)` 上看到 `Delete`，会以为和 `u.Delete()` 一样。实际一个走软删除、一个真删。

**更糟的是 `Update`**：它是「全字段写入」——正是 M4 修掉的 F8（`Save()` 总是重写所有列）。保留它等于给那个 bug 留了个后门。

**证据**：全仓库零使用（含测试与示例）。

**改法**：直接删除。

- 单条更新用 `u.Save()`（有脏检查）
- 单条删除用 `u.Delete()`（软删除 + 事件）
- 需要绕过模型层时，用 `db.Table(conn, "user").Where(...).Delete()`——**显式写出表名，用户就知道自己在绕过模型**

### 2. `Base.Count(name)` → `Base.RelationCount(name)`

**问题**：与 `Model.Count()` 同名。

```go
m.Count()             // 行数
users[0].Count("posts")  // 关联条数（读的是 WithCount 的缓存）
```

`users[0].Count("posts")` 读起来像「数一下用户」，实际是「读预载好的帖子数」。

**改法**：改名。`ToMap()` 输出的 `posts_count` 字段名不变。

**代价**：migration-guide 与 m4-notes 里的示例要改（已改）。

### 3. `Context.Set/Get` → `SetValue/Value`

**问题**：和 ThinkPHP 撞得最狠的一处。

```php
$request->get('page');    // TP：取查询参数
```
```go
c.Get("page")             // 实际取的是「中间件存的值」，返回
                          // (any, bool)，取查询参数要写 c.Query("page")
```

TP 用户看到 `c.Get` 的第一反应一定是取参数。返回 `(any, bool)` 也不像参数取值（那应该是 string）。

**证据**：框架内部零使用（`config` 包里的 `c.Get` 是 `Config.Get`，不是这个）。

**改法**：`SetValue` / `Value`。名字直白说明「这是键值容器」。

### 4. `Context.JSON/String/Redirect` 去掉假 error；`String` 改名 `Text`

**问题一**：返回 `(*Response, error)`，但 error 恒为 nil。

```go
resp, err := c.JSON(data)     // 用户会写 if err != nil { ... }
```
```go
if err != nil {               // 永远不成立
```

这是纯噪音，还会让初学者以为 JSON 序列化可能失败（实际失败在 `WriteTo` 时才发生）。

**问题二**：`c.String(s)` 返回的是 `HTML(s)`——名字说 String，行为是 HTML。

**改法**：

```go
c.JSON(v, 201)      // *Response
c.Text(s)           // *Response，text/plain
c.Redirect(url)     // *Response
```

handler 里写 `return c.Redirect("/login"), nil`。多打 5 个字符，换来没有假分支。

> 只是返回数据时不必用这些方法——`return map[string]any{...}, nil` 会自动协商成 JSON。

### 5. `Context.HeaderOf(key)` → `GetHeader(key)`

**问题**：方法叫 `HeaderOf`，注释却写「http.Request 有同名字段」。名字和意图不符。

**改法**：`GetHeader`，与 `net/http` 的 `Header.Get` 一致。字段名冲突无法避免（内嵌 `*http.Request` 就有 `Header`），但方法名可以贴合习惯。

### 6. `Query.FindAll()` 并入 `Select()`

**问题**：两个方法完全等价（`FindAll` 只是 `Select` 的实现体）。

**改法**：删 `FindAll`，实现体直接放进 `Select`（TP 名字，L0 对齐）。

### 7. 删除 `NewResponse(body []byte)`

**问题**：零使用。构造响应的公开入口已经有 `HTML` / `Text` / `JSON` / `Redirect` / `NoContent`，用户在什么场景下需要「裸字节 + 200」，想不出来。

### 8. `Base.OrmConn()` → `Base.Conn()`

**问题**：包名已经在包路径里（`orm.Base.OrmConn`），前缀冗余。

**改法**：`Conn()`。不与 `Base` 的任何字段冲突。

---

## 四、保留但有争议

这几处当时犹豫过，最后决定不动，理由记在这里——**将来有人提「应该改成 X」，先看这一段**。

### 4.1 `Model[T]` 重复了 `db.Query` 的链式方法

`Model` 上有 `Where / WhereIn / Order / Limit / Field / WhereRaw / WhereGroup ...`，每个都是 `return m.q.Xxx(...)` 的一行包装，共 20 个。

**为什么不直接暴露 `m.Q`**：
- 暴露内部字段后，用户可以 `m.Q.Field(...)` 绕过 `Model` 的软删除条件与输出配置，得到不一致的行为
- 包装层的成本是 20 行样板，收益是「用户看到的每个方法都在框架控制下」

**什么时候会重新考虑**：如果 `db.Query` 增加大量新方法，包装层维护成本会超过收益。

### 4.2 `Relation(name)` 返回 `(any, bool)`

```go
v, ok := u.Relation("posts")
posts, _ := v.([]*Post)          // 必须类型断言
```

**为什么不返回泛型**：Go 不支持泛型方法，`func (b *Base) Relation[T any](name string) T` 编译不过。

**替代方案都被否掉了**：
- 返回 `any` + 让用户断言：安全（断言失败 panic 可预期），但啰嗦 ← **当前选择**
- 提供 `orm.RelationOf[T](u, "posts")` 包级泛型函数：可行，但等于承认实例方法不够用，反而更绕

**建议用法**：优先用关联描述符本身（`u.Posts().Get()`），它会命中缓存，零 SQL：

```go
posts, err := u.Posts().Get()    // 预载过就直接读缓存
```

`Relation()` 留给「关联名是动态的」场景（例如通用导出工具）。

### 4.3 包级函数与实例方法双套

```go
config.String("app.name")        // 包级，用默认实例
c.Config().String("app.name")    // 实例
log.Error("x")                   // 包级
c.Log().Error("x")               // 实例
cache.Get(ctx, "k")              // 包级
c.Cache().Get(ctx, "k")          // 实例
```

这是**有意保留的 TP 心智**（Facade 的替代物）。包级函数背后是一个可替换的默认实例，`app.Boot()` 时注入，`risetest` 里换成隔离实例。

代价是「同一个功能两个入口」。收益是迁移成本低——TP 用户习惯 `Config::get()`，改成 `config.String()` 几乎是肌肉记忆。

### 4.4 `Model.Create(&u)` 与 `u.Save()` 都能插入

```go
m.Create(&u)      // 显式：走模型层插入
u.Save()          // 隐式：根据 exists 标记判 insert / update
```

**为什么都留**：`Save()` 是 TP 的心智（`$user->save()`），`Create()` 是 Go 里更明确的写法。两者走同一条内部路径（`Base.insert`），行为完全一致（都触发事件、都填时间戳）。

**建议**：新代码用 `Create()`（意图明确）；从 TP 迁过来的代码用 `Save()`（改动最小）。

### 4.5 `App.Run(addr ...string)` 可变参数只用一个

```go
app.Run()          // 地址取配置
app.Run(":9000")   // 显式
```

**为什么不用 `Run(addr string)`**：那样零参调用就得写 `app.Run("")`，而「从配置读地址」是 99% 的场景。

### 4.6 `session.NewManager(store, opts ...func(*Options))` 没有 `WithXxx` 辅助

```go
session.NewManager(store, func(o *session.Options) { o.Cookie = "SID" })
```

对比 `upload.Option` 有 `AllowExt()` / `MaxSize()` 辅助函数。不一致。

**为什么暂时不改**：session 的配置基本都从 `config/session.yaml` 来，手写选项的场景几乎为零（只有测试在用）。等真的有需求再加，不提前设计。

---

## 五、稳定性承诺

从 `v0.1.0` 起：

| 范围 | 承诺 |
|---|---|
| `rise`、`orm`、`db`、`config`、`log`、`console`、`cache`、`session`、`validate`、`paginate`、`view/thinktpl`、`http/*` | **v1.x 内不破坏公开 API**（只增不改） |
| `db/grammar/mysql` | 实验性，可能调整（未在真实库验证） |
| `internal/*` | 随时可变 |
| `db/mock`、`risetest`、`scaffold` | 工具性质，行为可变，但签名尽量稳定 |

「破坏」的定义：删符号、改签名、改语义。新增方法、新增字段、新增包都不算。

---

## 六、待定（v1.0 前必须决定）

| 项 | 现状 | 需要决定什么 |
|---|---|---|
| `Model[T]` 的包装层 | 20 个一行方法 | 如果 `db.Query` 继续变大，是否改为嵌入 + 选择性转发 |
| 多态 `MorphTo` | 不提供（ADR-18） | 是否提供 `orm.MorphOf[T]` 让用户按类型显式取 |
| 模板自定义标签 | 不支持 | 需要先看到一个真实的注册需求，不凭空设计 |
| `db/mock` 的定位 | 录音式回放 | 是否升级为「期望匹配」（目前只按调用顺序返回） |
| `console` 的交互式确认 | 不支持 | `--yes` 是否够用 |

---

## 附：被否掉的改动

审查时提过但没做的，记下来免得反复纠结：

| 提议 | 否决理由 |
|---|---|
| `Context` 拆成 Request / Response 两个类型 | TP 用户习惯「一个对象全都有」，拆了迁移成本更高；`c` 现在 40 个方法，还在可接受范围 |
| `Handler` 改成 `func(*Context) error`（响应自己写） | 失去「return 数据自动协商」这个最有价值的便利 |
| `orm.Base` 改名 `orm.Model`（对齐 TP 的 `extends Model`） | `Model` 这个名字已被泛型句柄 `orm.Model[T]` 占用，重名更糟 |
| 关联构造器改成 `orm.HasMany[Post]{...}` 结构体字面量 | 需要导出 `relationCore` 的字段，等于把内部结构变成 API |
| `paginate.Page.HTML()` 改名 `Render()` | `HTML` 直白说明产物是什么 |
