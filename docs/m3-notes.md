# M3 · 数据层落地记录

> 日期：2026-12-06 · PostgreSQL 18（本地 127.0.0.1:5432）· pgx v5.13.0

M3 的目标是**把 M0 里只做了"形状"的数据层放到真实数据库上验证**。M0/M1 用的 `db/mock` 只回放数据、不执行 SQL，因此占位符编号、标识符引用、类型映射、事务语义这些都还没被证明过。

结论：**查询构造器与 ORM 的核心路径已在真实 PG 上跑通**，但方言层仍是 PG 专用。

---

## 一、验证清单

| 能力 | 结论 | 备注 |
|---|---|---|
| `INSERT ... RETURNING id` | ✅ | 取代 `LastInsertID`，`InsertGetID` 直接拿回主键 |
| 标识符引用 `"user"` | ✅ | `user` 是 PG 保留字，不加引号必炸；`quoteIdent` 已统一处理 |
| `$n` 占位符编号 | ✅ | 嵌套 `WhereGroup` + 多条件连续编号无冲突 |
| `WHERE ... IN (...)` | ✅ | 空切片生成 `1 = 0`（恒假），不会拼出非法 SQL |
| `WHERE ... BETWEEN` | ✅ | |
| `IS NULL` / `IS NOT NULL` | ✅ | |
| `WhereTime(today/week/month/year)` | ✅ | 生成半开区间（`>= 起点 AND < 终点`），可用索引 |
| `jsonb` 取值 `->>` | ✅ | 字段表达式原样透传 |
| `jsonb` 包含 `@>` | ✅ | 通过 `WhereRaw` + 类型转换 |
| `Count()` | ✅ | `COUNT(*) AS "__count"` |
| `Update` / `Delete` 影响行数 | ✅ | `RowsAffected` 与预期一致 |
| 事务提交 / 回滚 | ✅ | 返回 error 即回滚，`panic` 也会回滚 |
| 嵌套事务（SAVEPOINT） | ✅ | 内层失败只回滚到 savepoint，外层继续 |
| `orm.Model[T]` Create→Find→Save→Delete | ✅ | 主键回填、`Exists()` 状态、字段解码全部正确 |
| 模型在事务中（`orm.Of[T](tx)`） | ✅ | `Tx` 实现 `db.Conn`，可直接当连接用 |

测试位置：

- `db/pgx/pgx_test.go` —— 连接、RETURNING、影响行数、事务、savepoint
- `db/pgx/query_test.go` —— 构造器 8 类查询 + 嵌套条件 + JSONB
- `orm/integration_test.go` —— 模型 CRUD、事务内模型、链式查询

连不上数据库时这些测试**自动跳过**（`t.Skip`），所以没有 PG 的 CI 也能跑单元测试。

---

## 二、踩到的坑

### 1. PostgreSQL 没有 `LastInsertID`

`db.Result` 的 `LastInsertID()` 在 PG 上永远返回 `ErrNoLastInsertID`。这不是缺陷，是提醒：**PG 的自增只能靠 `RETURNING`**。

因此 `Query.InsertGetID(data, pk)` 在 pk 非空时走 `Query()` 而不是 `Exec()`——用查询通道读回主键。这个分支在 M0 就用 mock 写好了，M3 验证它确实是对的。

### 2. `pgx.Rows.Close()` 没有返回值

`db.Rows` 接口要求 `Close() error`，而 pgx 的 `Close()` 无返回。适配层需要显式覆盖：

```go
func (r *rows) Close() error {
	r.Rows.Close()
	return nil
}
```

### 3. `Value()` 会重复添加字段

`Value(field)` 内部会 `Field(field)`，如果调用方已经设过 `Field`，就会生成 `SELECT "data"->>'name', data->>name` —— 第二个被当成列名，报 `column "name" does not exist`。

修正：只在未显式指定字段时才自动加：

```go
n := q
if len(q.fields) == 0 {
	n = q.Field(field)
}
```

### 4. `WhereTime` 的第一版是无效 SQL

M0 的占位实现生成 `WHERE created_at today`（直接拼字符串）。M3 换成 `date_trunc` 半开区间。

**教训**：占位实现一定要有个"迟早要改"的标记。当时注释写了"M3 实现"，但如果没有真实库测试，它很可能会一路带到发布。

### 5. 端口冲突不会有明显报错

验证 `/db/ping` 时用了 18082，那个端口被另一个进程（`redstar*`）占着。`go run` 失败后日志是空的，curl 打到的是别人的服务，返回了一串不是我们格式的 JSON。

**排查方式**：先看响应的格式对不对——`{"success":false,...}` 和我们的 `{"code":404,"msg":...}` 明显不是一个东西。换端口（19099）后一次通过。

---

## 三、延迟连接的设计取舍

`Boot()` **不连接数据库**，只有第一次调用 `App.DB()` / `c.DB()` 时才建连接池，并用 `sync.Once` 缓存结果与错误。

理由：数据库短暂不可用不应该阻止服务启动（尤其容器编排里 DB 往往后于应用就绪）。代价是**连接错误会推迟到第一次查询**，所以 `/db/ping` 这类健康检查接口是必要的。

生产环境如果希望"连不上就拒绝启动"，在 `main` 里主动调用一次 `app.DB()` 即可。

---

## 四、尚未覆盖（M3 之后的债）

| 缺口 | 影响 | 计划 |
|---|---|---|
| MySQL / SQLite 方言 | 只有 PG 能用 | M3.5：抽出 `Grammar` 接口，`$n` ↔ `?` 转换 |
| 迁移工具 | 建表靠手写 SQL 或 goose | 不自建，文档给 goose 集成（D7=A） |
| 模型关联（hasMany 等） | 无法 `With("Posts")` | M4 |
| 时间戳 / 软删除 / 获取器 | 需手写字段 | M4 |
| 脏检查 | `Save()` 更新全部非主键字段 | M4 |
| 连接中断重试 | 池会重连，但单次请求失败不自动重试 | 视需要再加 |
| `LISTEN/NOTIFY`、`COPY` | 未封装 | 用 `conn.Pool()` 直接调 pgx |

---

## 五、当前依赖

```go
require (
	gopkg.in/yaml.v3 v3.0.1
	github.com/jackc/pgx/v5 v5.13.0
)
```

`pgx` 是根包的直接依赖（`App.DB()` 需要它），这会增加约 2MB 二进制体积。这是有意的取舍：RiseGo 的目标场景是"有数据库的全栈应用"，为了省 2MB 而让每个用户自己接线不值得。

如果确实不需要数据库，可以使用 `rise new --no-db`（**尚未实现**，记录为待办）。

---

## 六、方言层（M3.5，同日完成）

### 6.1 为什么现在就做

M4 会新增大量 SQL 生成点：关联查询、`WithCount` 子查询、软删除条件、时间戳。如果这些一开始就长在"PostgreSQL 专用"的代码里，等要支持 MySQL 时就是全面返工。**在扩张之前先把边界划出来，成本最低。**

### 6.2 接口形态

```go
type Grammar interface {
	Name() string
	QuoteIdent(name string) string
	Placeholder(index int) string
	Pagination(limit, offset int) string
	InsertReturning(pk string) (suffix string, useQuery bool)
	TimeRange(quotedField string, rule TimeRule) (cond string, args []any, ok bool)
}
```

6 个方法覆盖了当前所有差异点。`db.Query` 只负责「结构」（哪些字段、什么条件、怎么排序），具体怎么引用、怎么占位、怎么分页、怎么表达时间，全部交给方言。

驱动通过 `GrammarProvider` 声明自己用哪种方言：

```go
type GrammarProvider interface { Grammar() Grammar }
```

没声明的连接（例如 `db/mock`）退回 `DefaultGrammar`（PostgreSQL）。

### 6.3 与规划的偏离

规划里写的是 `db/grammar/pgsql` 独立包。实际实现把 **PG 方言内置进 `db` 包**（`DefaultGrammar`），原因：

- `grammar/pgsql` 需要 import `db` 来实现接口，而 `db` 又需要一个默认方言 → 循环依赖；
- PG 是本框架的首选数据库，"默认方言"本就该零配置可用。

MySQL 仍然是独立包 `db/grammar/mysql`，符合规划。

### 6.4 MySQL 实现：为了证明抽象是诚实的

一个只有单个实现的接口往往会悄悄长成那个实现的形状。所以写了第二个实现：

| 差异点 | PostgreSQL | MySQL |
|---|---|---|
| 标识符 | `"user"` | `` `user` `` |
| 占位符 | `$1, $2` | `?` |
| 分页 | `LIMIT 10 OFFSET 20` | `LIMIT 20, 10` |
| 取主键 | `RETURNING "id"` | `LastInsertID()` |
| 今天 | `date_trunc('day', now())` | `CURDATE()` |

有一条测试专门守着这件事：**同一份构造器代码换方言必须产出不同 SQL**。如果哪天有人把方言逻辑硬编码回 `Query`，这条测试会立刻失败。

### 6.5 状态与限制

- PostgreSQL：完整，真实库验证（见前五节）。
- MySQL：**只经过 SQL 字符串单元测试，未在真实 MySQL 上跑过**。标为实验性。
- 未覆盖：`ILIKE`（PG 大小写不敏感 LIKE）、`ON CONFLICT`/`ON DUPLICATE KEY`、窗口函数、`RETURNING *` 多列。

### 6.6 调用点迁移清单

| 原位置 | 现在 |
|---|---|
| `quoteIdent()` 包级函数 | `Grammar.QuoteIdent` |
| `fmt.Sprintf("$%d", n)` | `Grammar.Placeholder(n)` |
| `LIMIT %d OFFSET %d` 硬编码 | `Grammar.Pagination(limit, offset)` |
| `" RETURNING " + pk` 硬编码 | `Grammar.InsertReturning(pk)` |
| `date_trunc(...)` 硬编码 | `Grammar.TimeRange(field, rule)` |

`db.Query` 里已经没有任何数据库专有字符串。
