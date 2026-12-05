# M4 · 模型层（进行中）

> 日期：2026-12-06 · 目标模型：模型关联、自动时间戳、软删除、类型转换、获取器/修改器、脏检查

M4 拆成两批做：**先做与"数据正确性"直接相关的三项**（时间戳、软删除、脏检查），再做关联与取值器。原因是关联依赖前者的字段元数据，顺序反了要返工。

本轮完成：自动时间戳、软删除、脏检查（顺带修掉 M0 记录的 F8）。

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

## 四、尚未完成（M4 后半）

| 能力 | 说明 | 优先级 |
|---|---|---|
| 模型关联（7 类） | `HasOne/HasMany/BelongsTo/BelongsToMany/Morph*` + 预载 `With("Posts")` | 高 |
| 关联统计 | `WithCount/WithSum/...` | 中 |
| 类型转换 | tag `cast:"int,json,datetime"` | 中 |
| 获取器 / 修改器 | 约定方法 `GetXxxAttr` + 启动期扫描 | 高（TP 心智核心） |
| 模型事件 | `before_insert` 等 10 个 | 中 |
| 查询范围 | `scope` / `search` | 低 |

其中**关联**与**获取器**是 TP 心智最重的两块，也是最容易"形变"的地方：

- `$user->posts` 在 Go 里只能是 `user.Posts().Get()`；
- `$user->nickname` 触发 `getNicknameAttr` 在 Go 里只能是 `user.Attr("nickname")`。

这两个偏离需要写进迁移指南，并给出"为什么"——不是做不到，而是 Go 不允许拦截字段访问。
