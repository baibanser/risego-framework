# 参与开发

## 环境

| 依赖 | 版本 | 用途 |
|---|---|---|
| Go | 1.27+ | |
| PostgreSQL | 16+（CI 用 18） | 集成测试；没有也能跑，相关用例会自动 skip |
| Redis | 6+ | 缓存/会话驱动测试；同上 |

数据库连接通过环境变量覆盖，默认值对应本地开发：

```bash
RISEGO_PG_HOST=127.0.0.1
RISEGO_PG_PORT=5432
RISEGO_PG_USER=root
RISEGO_PG_PASSWORD=root
RISEGO_PG_DATABASE=risego_test   # 不存在时测试会自动创建
```

Redis 固定连 `127.0.0.1:6379`（无密码），不可用时 `session` 的 redis 用例会 skip。

## 常用命令

```bash
make test     # go test ./...
make race     # go test -race ./...    ← 提交前必须过
make lint     # gofmt + go vet + staticcheck
make bench    # 基准测试
make build    # 编译 CLI 到 bin/rise
make smoke    # rise new 一个临时项目并构建（端到端）
```

## 提交前检查

CI 会跑这几步，本地先过一遍能省一次往返（或直接 `./scripts/check.sh` 全跑）：

```bash
gofmt -l .              # 应该没有输出
go vet ./...
go test -race ./...
go run honnef.co/go/tools/cmd/staticcheck@latest ./...
go run ./tools/doccheck     # 导出符号文档注释 + 弃用规范标记
go run ./tools/depcheck     # 依赖方向（根包 fan-in 白名单 + db 底层纯净）
```

新包要依赖根包，必须先在 `tools/depcheck/main.go` 白名单里登记理由。

## 测试约定

**1. 需要数据库的测试用 `internal/testdb`，不要自己连。**

```go
conn := testdb.Open(t) // 连不上会 t.Skip，不会让 CI 因环境问题红
```

**2. 断言「结构」，不要断言「关键词」。**

这条是踩出来的。曾经有个测试：

```go
if !strings.Contains(body, "pagination") { ... }  // ✗
```

转义后输出是 `&lt;ul class=&#34;pagination&#34;&gt;`，仍然包含 "pagination"，于是 bug 存活到用户手里。正确写法是断言真实标签：

```go
if !strings.Contains(body, `<ul class="pagination">`) { ... }
```

关键词断言对转义、编码、截断全都免疫不了。

**3. 种子数据要让形状不「巧合」。**

`BelongsTo` 的取值方向写反过，测试全绿——因为种子数据里 `post.id` 恰好等于 `user.id`。加了 4 条帖子才暴露。

所以：**同一张表的测试数据，主键与外键不要碰巧一一对应**。

**4. 性能敏感处断言查询次数，不是「应该更快」。**

```go
if got := conn.QueryCount(); got != 2 { ... }   // With 预载：一次 IN + 分桶
```

## 代码约定

**1. 错误信息说「怎么办」，不只是「哪里错了」。**

```go
fmt.Errorf("rise: database.host is empty in config/database.yaml")       // ✓
fmt.Errorf("config error")                                              // ✗
```

**2. 导出符号必须有文档注释。**

`make lint` 里的 `doccheck` 会检查（`go run ./tools/doccheck`）。这条不是形式主义：
`pkg.go.dev` 上缺注释的符号很不专业，而那是用户 `go get` 之后第一眼看到的东西。

最好的文档是可执行的：包注释里写「是什么、为什么」，用法示例放 `Example` 函数
（`example_test.go`），`go test` 会验证输出，代码变了示例就红。

**3. 注释写「为什么」，不写「是什么」。**

```go
// 快照必须取自解码后的结构体字段，而不是原始行：
// 原始行里是 int64，字段可能是 int，类型不一致会让脏检查误判。
b.origin = snapshot(rv, mt)
```

代码本身已经说明「是什么」了。

**4. 形变必须有注释说明「为什么不能 1:1」。**

例如获取器为什么要显式调 `Attr()`——不是偷懒，是 Go 不允许拦截字段访问。这类注释会被搬进迁移指南，所以写的时候就想清楚读者是谁。

**5. 不要引入「只有一个实现」的抽象接口。**

`db.Grammar` 能做出来，是因为写了 MySQL 实现倒逼它诚实。只有一个实现的接口会长成那个实现的形状。

## 提交信息

```
<type>(<scope>): <一句话>

- 具体改了什么
- 为什么这么改

测试：N 包全绿，-race 通过
```

`type` 用 `feat` / `fix` / `refactor` / `docs` / `test` / `chore`。

一个提交只做一件事。混合提交（顺手重构 + 顺手修 bug）会让 diff 无法评审。

## 文档

改动公开 API 时同步更新：

- `README.md` —— 用法层面的变化
- `docs/migration-guide.md` —— 影响 TP 迁移心智的变化（新增/修改形变）
- `docs/m<N>-notes.md` —— 实现决策与踩过的坑
- `docs/compatibility-policy.md` —— 兼容性承诺（弃用、breaking、版本规则）

**踩坑记录比代码更有价值**：代码能读出来，当时的取舍读不出来。
