# M4 · 模型层（进行中）

> 日期：2026-12-06 · 目标模型：模型关联、自动时间戳、软删除、类型转换、获取器/修改器、脏检查

M4 拆成两批做：**先做与"数据正确性"直接相关的三项**（时间戳、软删除、脏检查），再做关联与取值器。原因是关联依赖前者的字段元数据，顺序反了要返工。

**完成顺序**（按数据流的依赖关系自底向上）：

```
类型转换  →  取值器 / 输出  →  模型事件  →  关联与预载
（值怎么变）  （值怎么出）     （何时触发）   （值怎么连）
```

已完成第一批（时间戳 / 软删除 / 脏检查）与第二批（类型转换 / 取值器 / 输出）。
第三批（事件）与第四批（关联）待做。

---

## 一、模型能力速查

```go
type Article struct {
	orm.Base               // 必须：提供 Save/Delete/Exists
	orm.SoftDeletes        // 可选：软删除
	ID        int64     `db:"id" pk:"true"`
	Title     string    `db:"title"`
	CreatedAt time.Time `db:"created_at"`  // 按字段名自动识别
	UpdatedAt time.Time `db:"updated_at"`  // 同上
}
```

| 能力 | 触发方式 | 行为 |
|---|---|---|
| 自动时间戳 | 字段名 `CreatedAt` / `UpdatedAt` + `time.Time` | 创建时写两个，更新时只刷新 `UpdatedAt` |
| 脏检查 | 嵌入 `Base` 且记录来自查询 | `Save()` 只更新变化过的列 |
| 软删除 | 嵌入 `SoftDeletes` | `Delete()` 写 `deleted_at`；查询自动加 `IS NULL` |
| 恢复 | `Restore()` | 置空 `deleted_at` |
| 查已删除 | `WithTrashed()` / `OnlyTrashed()` | 去掉/反转软删除条件 |
| 类型转换 | tag `cast:"json,array,timestamp,datetime,bool"` | 读写两端自动编解码 |
| 获取器 | 方法 `GetXxxAttr(v any) any` | `Attr()` / `ToMap()` 时生效 |
| 修改器 | 方法 `SetXxxAttr(v any) any` | `SetAttr()` 时生效 |
| 输出控制 | `Hidden` / `Visible` / `Append` | 查询级与实例级都支持 |

---

## 二、三个设计选择

### 1. 时间戳靠「字段名约定」，不加 tag

```go
CreatedAt time.Time `db:"created_at"`
```

只要字段叫 `CreatedAt` 且类型是 `time.Time` 或 `*time.Time`，就自动成为时间戳。理由：TP 也是约定优先（`$autoWriteTimestamp`），而 Go 的 tag 已经够多了——`db`、`pk`、`form`、`json`、`validate`，再加一个 `timestamp` 只会增加认知负担。

需要改列名时用 `db` tag，不需要额外开关。

### 2. 软删除靠「嵌入类型」，不靠配置

```go
orm.SoftDeletes   // 内含 DeletedAt *time.Time `db:"deleted_at"`
```

嵌入即生效，无需 `$deleteTime` 之类配置。`deleted_at IS NULL` 这个条件在 `Of[T]()` 构造查询时就加上了，而不是在执行时拼接——所以 `WithTrashed()` 只需重建查询即可。

### 3. 脏检查的快照必须取自「解码后」，不是「原始行」

这是本轮踩到的坑：

```
原始行 map:  age = int64(18)      ← 数据库驱动返回
结构体字段:  Age int    = 18        ← 解码后
```

如果拿原始行当快照，`int64(18) != int(18)`，`reflect.DeepEqual` 判定为"变了"，于是**每次 Save 都会把所有整型字段重写一遍**，脏检查等于没做。

修正：`decodeInto` 在字段全部赋值之后再做快照。代价是每个字段多一次 `Interface()`，换来的正确性值得。

同一个坑还有一个变体：如果 `Save()` 总是刷新 `updated_at`，那"无变更"永远会产出一条 UPDATE。所以现在的逻辑是——**先算业务字段差异，为空就直接返回，连时间戳都不碰**。这与 TP 的 `getChangedData()` 行为一致。

---

## 三、验证结果（真实 PostgreSQL 18）

| 用例 | 结论 |
|---|---|
| `Create` 后 `CreatedAt`/`UpdatedAt` 非零 | ✅ |
| 修改字段后 `Save`，`UpdatedAt` 变新 | ✅ |
| 无修改 `Save`，`UpdatedAt` 不变（不产生 SQL） | ✅ |
| 软删除后默认查询查不到 | ✅ |
| `WithTrashed` 包含、`OnlyTrashed` 只取 | ✅ |
| `Restore` 后恢复可见 | ✅ |
| 未嵌入 `SoftDeletes` 时 `Delete` 为物理删除 | ✅ |

测试文件：`orm/features_test.go`

---

## 四、类型转换与取值器（第二批）

### 4.1 cast 只保留 Go 真正需要的几种

Go 的字段本身有类型，所以 TP 里大部分 cast（integer/float/boolean）在 Go 里是多余的。
真正需要的是「数据库表示」与「Go 表示」不一致的几种：

| cast | 数据库 | Go |
|---|---|---|
| `json` | `jsonb` / `text` | `map` / `slice` / `struct` |
| `array` | `text`（逗号分隔） | `[]string` |
| `timestamp` | `int`（Unix 秒） | `time.Time` |
| `datetime` | `text` | `time.Time` |
| `bool` | `int`(0/1) | `bool` |

### 4.2 获取器靠「约定方法 + 启动期扫描」

```go
func (p *Profile) GetNicknameAttr(v any) any { return "<" + fmt.Sprint(v) + ">" }
func (p *Profile) SetPasswordAttr(v any) any { return "hashed:" + fmt.Sprint(v) }
```

`meta` 构建时扫描 `*T` 的方法集（注意必须是指针方法集，值类型看不到指针接收者），
把 `GetXxxAttr` → 列名 `xxx` 存进 map。运行期只查 map + `reflect.Call`，不再做方法名匹配。

签名统一成 `func(v any) any`：Go 无法表达可变签名，固定下来反而让实现者少纠结。
TP 的 `getXxxAttr($value, $data)` 里的 `$data`（整行数据）没有提供——需要整行时可以在
获取器里访问 `p.Attr(...)`，因为方法接收者就是模型本身。

### 4.3 「属性访问自动套获取器」只能降级

这是 Go 与 PHP 最本质的差异之一：

```php
$user->nickname;            // TP：自动触发 getNicknameAttr
```
```go
u.Nickname                  // Go：原始值，不触发
u.Attr("nickname")          // 显式调用才触发
```

不是做不到，是 Go 不允许拦截字段访问。这是 L2 级形变，已写进迁移指南的「已知差异」。

---

## 五、第二个坑：脏检查对 map/slice 失效

```go
got.Meta["level"] = 9
got.Save()          // 什么都没更新，也不报错
```

原因：快照存的是 `rv.Field(i).Interface()`，对 map 来说那是**引用**。
改 map 内容等于同时改了快照，`DeepEqual` 永远相等，脏检查认为"没变化"。

修正：**快照存「可写入数据库的形式」而不是 Go 值**。

- `json` 字段存 `json.Marshal` 后的 bytes
- `array` 字段存 `"a,b,c"` 字符串
- 普通字段存原值

`changedData` 同样先把当前值编码再比较。附带好处：时间、浮点等类型差异也不会误判。
代价是每次 `Save()` 多做一次编码——`Save` 不是热路径，可以接受。

这个坑和上一批的 `int64 vs int` 是同一类问题：**快照必须存「稳定表示」，不能存「当前对象」**。

---

## 六、尚未完成（M4 后半）

| 能力 | 说明 | 优先级 |
|---|---|---|
| 模型事件 | `before_insert` 等 10 个钩子 | 中（先做，关联写入要复用） |
| 模型关联（7 类） | `HasOne/HasMany/BelongsTo/BelongsToMany/Morph*` + 预载 `With("Posts")` | 高 |
| 关联统计 | `WithCount/WithSum/...` | 中 |
| 查询范围 | `scope` / `search` | 低 |

其中**关联**与**获取器**是 TP 心智最重的两块，也是最容易"形变"的地方：

- `$user->posts` 在 Go 里只能是 `user.Posts().Get()`；
- `$user->nickname` 触发 `getNicknameAttr` 在 Go 里只能是 `user.Attr("nickname")`。

这两个偏离需要写进迁移指南，并给出"为什么"——不是做不到，而是 Go 不允许拦截字段访问。

---

## 七、模型事件（第三批）

### 7.1 用接口，不用注册

```go
func (u *User) BeforeInsert() error {
	if u.Name == "" { return errors.New("name required") }
	return nil
}
```

10 个钩子各自对应一个接口（`BeforeInserter` / `AfterUpdater` …）。选接口而不是注册回调的理由：

- **编译期校验**。写错方法名（`BeforInsert`）会变成一个没被调用的普通方法，注册式则要到运行时才静默失效。
- **零框架开销**。类型断言比查表快，也不需要维护事件名常量。

事件返回 `error` 会中断操作，SQL 不会执行。

### 7.2 顺序

```
insert:  before_write → before_insert → SQL → after_insert → after_write
update:  [算差异] → before_write → [重算差异] → before_update → SQL → after_update → after_write
delete:  before_delete → SQL → after_delete
restore: before_restore → SQL → after_restore
```

与 TP 有一处**刻意的差异**：

> TP 会先触发 `before_write`，再算差异；即使最终没有任何字段变化，`before_write` 也已经跑过了。

我们改成 **先算差异，没变化就直接返回（不触发任何事件）**。理由：一个叫 `before_update` 的事件监听器，不应该在"根本不更新"时被调用——那种"事件触发了但什么也没发生"的行为是排查问题的噩梦。

`before_write` 可能修改字段，所以触发后会**重新计算一次差异**，确保改动被写回。

---

## 八、关联（第四批，部分）

### 8.1 形态

```go
type User struct {
	orm.Base
	ID   int64  `db:"id" pk:"true"`
	Name string `db:"name"`
}

func (u *User) Posts() *orm.HasMany[Post] {
	return orm.HasManyOf[Post](u, "posts", "user_id", "id")
}
```

用法：

```go
posts, _ := user.Posts().Get()                             // 惰性
users, _ := orm.Of[User](conn).With("posts").Select()      // 预载
v, ok := users[0].Relation("posts")                        // 读缓存
```

已实现：`HasOne` / `HasMany` / `BelongsTo` + 预载 + 惰性。
未实现：`BelongsToMany` / `HasManyThrough` / `Morph*` / 嵌套 `With("posts.comments")` / `WithCount`。

### 8.2 缓存机制

关联数据存在 `Base.relations` 里（`map[string]any`）。`Get()` 先查缓存，命中就不查库；
预载时由框架直接写入缓存。所以「预载过的关联再调 `Get()`」是零 SQL 的。

### 8.3 为什么必须显式写关联名

```go
orm.HasManyOf[Post](u, "posts", "user_id", "id")
//                      ↑ 关联名
```

Go 拿不到"调用该方法时的字段名"，无法像 TP 那样靠方法名 `posts()` 自动推断。
显式传名字还有额外好处：缓存键、`With("posts")` 的匹配、错误信息都依赖它，明确比推断可靠。

### 8.4 踩坑：从属关联的取值方向是反的

三个关联的「谁读哪个键」方向不同：

| 关联 | 父对象取值 | 子/对端表匹配 |
|---|---|---|
| `HasMany` / `HasOne` | 父表**主键** `id` | 子表**外键** `user_id` |
| `BelongsTo` | 父表**外键** `user_id` | 对端表**主键** `id` |

第一版统一用 `localKey` 取值，结果 `BelongsTo` 拿的是帖子自己的 `id` 去匹配用户 `id`——
**在种子数据里 post.id 恰好等于 user.id，测试全绿**。直到加了 4 条帖子（id 1..4 对 user_id 1,1,2,2）
才暴露：第 2 条帖子（user_id=1）拿到了 bob。

修法：`relationCore` 增加 `parentKey`，按关联类型决定方向。

这条值得记住：**能被数据巧合掩盖的 bug，只有"数据形状不再巧合"时才会现行**。

### 8.5 N+1 的量化证明

测试里加了一个 `countingConn`（包装 `db.Conn` 统计 Query 次数）：

| 方式 | 3 个用户 + 4 篇帖子 | 查询次数 |
|---|---|---|
| `With("posts")` | 一次 IN 查询 + 分桶 | **2** |
| 循环 `u.Posts().Get()` | 每个用户一次 | **4**（1 + 3） |

不是"应该更快"，是**断言了具体次数**——以后谁把预载改坏了，这条测试会立刻失败。

---

## 九、关联补齐（第五批）

已实现全部 7 类：

| 关联 | 形态 | 查询次数（预载） |
|---|---|---|
| `HasOne` | 父表主键 → 子表外键 | 2 |
| `HasMany` | 同上 | 2 |
| `BelongsTo` | 父表外键 → 对端表主键 | 2 |
| `BelongsToMany` | 中间表（父, 子） | **3** |
| `HasManyThrough` | 父 → 中间表 → 目标表 | **3** |
| `MorphOne` | `xxx_id` + `xxx_type` | 2 |
| `MorphMany` | 同上 | 2 |

### 9.1 多对多：不用 JOIN

```go
func (u *User) Roles() *orm.BelongsToMany[Role] {
	return orm.BelongsToManyOf[Role](u, "roles", "user_role", "user_id", "role_id")
}
```

预载走三段：父表 → `WHERE user_id IN (...)` → 角色表 `WHERE id IN (...)`，然后在内存里按
「子 ID → 父键列表」反向分桶（一个子可能属于多个父）。

不用 JOIN 的原因：`db.Query` 目前没有 join 能力，硬加会引入列名前缀、结果去重、嵌套映射
一整套复杂度。3 次索引查询在绝大多数场景下比一条 JOIN 更便宜，且代码简单得多。

代价：中间表的附加列（`withPivot`，比如 `created_at`、`sort`）暂不支持。需要时用
`db.Table(conn, "user_role")` 直接查——这比塞进关联 API 更清楚。

### 9.2 通过关联：两段查询

```go
func (u *User) Comments() *orm.HasManyThrough[Comment] {
	return orm.HasManyThroughOf[Comment](u, "comments", "post", "user_id", "post_id")
}
```

`user → post（user_id） → comment（post_id）`。预载时先拿中间表的所有 `(user_id, post_id)`，
再一次性查 comment，最后按 `post_id → user_id` 映射回各个用户。

### 9.3 多态：MorphOne / MorphMany 做了，MorphTo 故意不做

```go
func (p *Post) Notes() *orm.MorphMany[Note] {
	return orm.MorphManyOf[Note](p, "notes", "commentable")
}
// 子表需要 commentable_id + commentable_type
// type 值 = 父模型的表名（post / video …）
```

**`MorphTo` 没有实现，而且是有意的。**

TP 里 `$comment->commentable` 会根据 `commentable_type` 动态返回 Post 或 Video 对象。
Go 做不到：`MorphToOf[T]` 的 `T` 在编译期就固定了，运行期无法切换。如果硬做，返回值只能是
`any`，调用方要写类型断言——这比直接写两个 `BelongsTo` 更不安全：

```go
// 推荐写法：类型明确，编译期可查
func (c *Comment) Post() *orm.BelongsTo[Post] {
	return orm.BelongsToOf[Post](c, "post", "commentable_id", "id")
}
```

这是 L2 级形变（语义可保留，形态必须变），已记入迁移指南。用一个返回 `any` 的 API
去模拟"动态类型"，是把 PHP 的弱类型泄漏到 Go 里——不要做。

### 9.4 嵌套预载

```go
orm.Of[User](conn).With("posts.comments").Select()
```

`With` 的字符串被解析成一棵树，每一层仍是一次 `IN` 查询：

| 层级 | 查询 |
|---|---|
| users | 1 |
| posts | 1 |
| comments | 1 |
| 合计 | **3** |

测试里用 `countingConn` 断言了这个次数。任意深度都支持。

嵌套层的关联名校验发生在**预载时**（需要先有父数据才能知道下一层的模型类型），
所以空结果集时拼错名字不会报错——这是已知限制，写在测试注释里。

### 9.5 WithCount

```go
users, _ := orm.Of[User](conn).WithCount("posts").Select()
users[0].RelationCount("posts")        // 2
users[0].ToMap()["posts_count"] // 2
```

实现是一次 `GROUP BY fk` 查询，不需要加载子记录本身。`ToMap` 自动输出 `关联名_count`。

`BelongsTo` 的 count 恒为 1/0（语义上没必要统计），`HasOne`/`MorphOne` 也归一到 0/1。

### 9.6 一个漏掉的字段

`WithCount` 第一版报 `db: table not set`：`relationCore.childTable` 从来没被赋值——
之前所有预载都通过 `Of[T](conn)` 自行推导表名，所以从没暴露。加了 `childTableOf[T]()` 在
构造时填上。

教训：**结构体字段"看起来总会有人填"的时候，往往没人填**。新代码第一次用上它的时候就炸了。

---

## 十、虚拟字段与输出边界（写迁移指南时发现）

写 `examples/blog` 时踩到：`{$vo.status_text}` 渲染成空，而且不报错。

原因有两层：

1. **`ToMap()` 只遍历真实列**。`status_text` 没有对应表字段，只存在于获取器里，所以根本没进输出。
2. **虚拟字段的获取器入参是 `nil`**。没有列值可传，示例里 `if v.(int) == 1` 永远不成立。

### 10.1 修法一：虚拟字段自动进 ToMap

TP 的 `toArray()` 会把 `getStatusTextAttr` 定义的 `status_text` 一并输出。这里对齐：

```go
for col, gi := range mt.Getters {
    if _, isColumn := mt.ColIndex[col]; isColumn {
        continue          // 有列的走主循环
    }
    if len(b.visible) > 0 && !b.visible[col] { continue }
    if b.hidden[col] { continue }
    out[col] = callMethod(rv, gi, nil)
}
```

`visible` 是白名单语义，虚拟字段同样受约束——否则 `Visible("id")` 之后又冒出个 `status_text`，白名单就形同虚设。

### 10.2 修法二：约定「虚拟字段从接收者读其他字段」

签名统一 `func(v any) any` 不变，但要讲清楚 `v` 的语义：

| 字段类型 | `v` 是什么 |
|---|---|
| 有对应列 | 该列的原始值（对应 TP 的 `$value`） |
| 虚拟字段 | `nil` |

需要读其他字段时从接收者取——TP 的 `getXxxAttr($value, $data)` 里那个 `$data`，在 Go 里就是「方法接收者本身」：

```go
func (p *Post) GetStatusTextAttr(any) any {
    if p.Status == 1 { return "已发布" }   // p 就是那一行数据
    return "草稿"
}
```

比 TP 更好的是**类型安全**：`p.Status` 是 `int`，不是 `array` 里取出来的 `mixed`。

### 10.3 为什么这类问题只有真跑才会发现

`ToMap()` 不报错、模板不报错、编译也不报错——**只是输出空字符串**。单测断言 `m["status_text"] != nil` 能抓到；但如果测试只覆盖真实列，就永远发现不了。

这也是为什么值得有一个端到端示例：它不替代单测，但能抓到「模块都对、拼起来不对」的问题。
