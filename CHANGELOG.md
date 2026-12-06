# 变更日志

格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，
版本号遵循 [SemVer](https://semver.org/lang/zh-CN/)。

## [Unreleased]

### 计划中

- M6：模板自定义标签注册
- M8：文档站、基准对比报告

## [0.1.0] - 2026-12-06

首个可运行版本。目标是「能完整支撑一个 TP 风格业务系统」。

### 运行时内核

- `App`：`Boot` / `Run`（优雅退出）/ `Close`，生产环境强制关闭调试页
- `config`：YAML 加载、点语法、环境变量覆盖（只覆盖已存在键）、`Unmarshal` 到结构体、`.env`
- `container`：延迟工厂 + 记忆化 + 泛型 `Get[T]`，循环依赖显式 panic
- `log`：分级、按日分文件、JSON、`With` 固定字段
- `exception`：调试错误页（请求 + 堆栈），AJAX 自动降级 JSON

### 路由

- 压缩前缀树匹配（静态 71ns / 0 alloc）
- 命名路由 + `URL()` 反查，多余参数自动转查询串
- 405 / OPTIONS 区分（`Allow` 头）
- 路由分组、`Miss` 兜底

### 数据层

- `db`：链式查询构造器，`Where` / `WhereIn` / `WhereBetween` / `WhereTime` / `WhereGroup` 等
- `db.Grammar` 方言层：PostgreSQL 内置，MySQL 独立实现（实验性）
- `db/pgx`：pgx v5 驱动、连接池、事务与 SAVEPOINT、`QueryRow`
- `orm`：`Model[T]`、自动时间戳、软删除、脏检查、类型转换（json/array/timestamp/datetime/bool）
- `orm`：获取器/修改器（约定方法 + 启动期扫描）、虚拟字段、`Hidden`/`Visible`/`Append`
- `orm`：7 类关联（`HasOne`/`HasMany`/`BelongsTo`/`BelongsToMany`/`HasManyThrough`/`MorphOne`/`MorphMany`）
- `orm`：`With` 嵌套预载（每层一次 IN）、`WithCount`
- `orm`：模型事件 10 个钩子（接口式）
- `orm.TableNamer`：覆盖推断出的表名

### 输入输出

- `validate`：30 条规则、竖线语法、场景（固定校验顺序）、自定义消息与字段别名
- `paginate`：JSON / HTML 双输出，首尾 + 窗口分页条
- `http/binding`：表单/JSON 绑定、类型转换、蛇形回退
- `http/upload`：路径清理、扩展名白名单、随机文件名
- `cache`：memory / file / redis，类型保真编解码（int 不退化成 float64）
- `session`：memory / file / redis，HttpOnly Cookie，响应前自动落盘

### 模板

- `view/thinktpl`：ThinkPHP 语法编译成 `html/template`
- 支持变量/嵌套/索引、过滤器链、函数调用、`volist`、`foreach`、`if`/`elseif`/`else`、
  比较标签、`empty`、**`switch`/`case`/`default`**、**`for`**、`include`、`literal`、注释、
  `extend`/`block` 布局继承
- 默认 HTML 转义（与 TP 相反），`|raw` 显式关闭

### 工具

- `rise new` / `run` / `route:list` / `route:gen` / `make:controller` / `make:model` / `db:inspect`
- `console`：自定义命令（显式注册、未声明选项直接报错），内置 `list` / `route:list`
- 应用骨架（`scaffold/`，go:embed）
- `db:inspect`：读 `pg_catalog` 生成模型，含双向关联、可空指针、软删除识别

### 文档

- `docs/migration-guide.md`：TP5.1 → RiseGo 迁移手册
- `docs/m0-review.md` ~ `docs/m7-notes.md`：各阶段实现决策与踩坑记录
- `examples/basic` / `examples/blog`

### 补齐

- `rise.ErrResponseWritten` + `c.Abort()`：中间件直接写响应后告诉框架别再输出。
  此前中间件短路会导致 `superfluous WriteHeader`（页面看着正常，日志刷错误）
- handler 返回 `nil, nil` 时不再输出空响应，视为「响应已自行处理」
- `db/pgx` 归一化 `NUMERIC`：pgx 默认扫成 `pgtype.Numeric`，上层认不出来
  （表现为价格显示 0 且不报错），现在在驱动层转成 `float64`

### 示例与文档

- `examples/shop`：事务扣库存（并发 20 请求实测 12 成功 8 拒绝，无超卖）、
  关联预载、分页、会话鉴权、中间件短路
- `docs/guide/`：四篇入门（项目结构 / 数据与关联 / 事务与并发 / 登录与中间件）

### API 冻结审查（v0.1.0 前的调整）

审查记录见 [`docs/api-review.md`](docs/api-review.md)。已处理两类型问题：同名不同义、假信号。

- **删除** `Model.Update(&u)` / `Model.Delete(&u)`：与 `u.Save()` / `u.Delete()` 同名不同义，
  且前者是全字段覆盖（M4 修掉的 F8）、物理删除、不触发事件。批量操作请用 `db.Table(...)`
- `Base.Count(name)` → `Base.RelationCount(name)`：避免与 `Model.Count()`（行数）同名
- `Context.Set/Get` → `SetValue/Value`：`c.Get()` 会被 TP 用户误认为「取查询参数」
- `Context.JSON/String/Redirect` 去掉恒为 nil 的 error；`String` 改名 `Text`（原来返回的是 HTML）
- `Context.HeaderOf` → `GetHeader`
- `Query.FindAll` 并入 `Select`（两者原本完全等价）
- `Base.OrmConn` → `Base.Conn`
- 删除未使用的 `NewResponse`

### 文档

- 补齐全部导出符号的文档注释（3 个包注释 + 枚举常量 + 接口实现方法）
- 9 个可执行的 `Example`（根包 / db / orm），由 `go test` 验证输出，不会随代码变化而腐烂
- `tools/doccheck`：导出符号缺注释时 CI 失败（`make doc`）

### 已知限制

- 查询范围（`scope`）、缓存标签、会话 flash、表单令牌未实现
- `MorphTo` 有意不提供（Go 泛型无法在运行期切换类型，见 ADR-18）
- MySQL 方言只经过 SQL 字符串测试，未在真实库验证
- 模板的自定义标签注册未实现；`{php}` / `{assign}` 不支持（有意）

[Unreleased]: https://github.com/baibanser/risego-framework/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/baibanser/risego-framework/releases/tag/v0.1.0
