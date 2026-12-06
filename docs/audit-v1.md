# RiseGo v0.1.0 · 全面完成情况审查

> 审查日期：2026-12-06 · 基线：`f9f5735` / tag `v0.1.0`
> 对照物：ThinkPHP 5.1 源码（`thinkphp/library/think`，50,438 行 PHP）· 规划文档 `docs/risego-plan-v1.0.md`
> 代码量：RiseGo 23,146 行 Go（含测试与示例）
>
> **后续进展**：P0 批次已修（`Join/Alias/Group/Having/聚合/WhereLike 系/Success/Error/Validate`）。
> 逐项状态见 [`coverage-matrix.md`](coverage-matrix.md)。本文保留审查当时的原始发现，作为问题记录。

---

## 一句话结论

**框架的「骨架」已经立起来且质量不错，但「肌肉」远未长成**——规划 §5 对照矩阵里标为 L0（完全保留）的项目，实际完成度约 **45%**。最要命的是数据层：TP 的 `Query` 有 143 个公开方法，RiseGo 的 `db.Query` + `orm.Model[T]` 合计只覆盖了约 **40 个**，且**完全没有 JOIN、聚合、GROUP/HAVING**。

按规划自己的验收标准（§结语：*"一个写了三年 TP5.1 的开发者，第一天能不能不查文档写出增删改查"*），当前状态**不达标**——单表 CRUD 可以，但凡涉及关联列表、统计、报表的后台页面都会卡住。

---

## 一、量化对比

| 维度 | ThinkPHP 5.1 | RiseGo | 覆盖率 |
|---|---|---|---|
| 源码规模 | 50,438 行 PHP | 23,146 行 Go | 46%（不可直接比，Go 更紧凑） |
| `db.Query` 公开方法 | 143 | 约 27 | **19%** |
| ORM 公开方法 | ~90 | 约 45 | 50% |
| 模板内置标签 | 24 | 21 | **87%** |
| 验证规则 | 50+ | 36 | 72% |
| CLI 命令 | ~15 | 9 | 60% |
| 关联类型 | 8（含 MorphTo） | 7（有意不含 MorphTo） | 88%（符合 ADR-18） |

---

## 二、按规划 G1–G7 目标验收

| # | 目标 | 规划要求 | 实际状态 | 判定 |
|---|---|---|---|---|
| **G1** | 目录与命名约定同构 | 老用户能猜出 90% 文件位置 | `app/config/route/public/runtime/storage` 全部到位，脚手架可生成 | ✅ **达成** |
| **G2** | URL 形态同构 | `/index/user/read/id/1.html` 行为一致 | radix 路由、命名路由、405/OPTIONS 齐备；但**多模块自动解析、`.html` 后缀、`url_convert` 未验证** | ⚠️ **部分** |
| **G3** | 数据访问肌肉记忆可迁移 | `Where/Field/Order/Limit/Find/Select/Paginate/Insert/Update/Delete` 同名同序 | 这 10 个核心方法都在；但 **`Join/Alias/Group/Having/Union/Field 多表/聚合/Cache/Chunk/Cursor` 全缺** | ❌ **未达成** |
| **G4** | 模型心智可迁移 | `Get/Save/Delete/With` + 时间戳 + 软删除 + 获取器 + 7 类关联 | 全部实现，且质量好（脏检查、预载防 N+1 有测试） | ✅ **达成** |
| **G5** | 单二进制交付 | 含配置默认值、模板、静态资源、迁移脚本 | go:embed 脚手架已做；**示例未验证单一二进制包含模板** | ⚠️ **部分** |
| **G6** | 生产可用 | `-race` 全绿 + 基准不低于手写 90% | 21 包 `-race` 全绿；静态路由 71ns / 全链路 1171ns | ✅ **达成** |
| **G7** | 迁移成本可度量 | 真实 TP5.1 小项目的完整迁移样例 | `examples/blog`（9 环节）+ `examples/shop`（事务/鉴权） | ⚠️ **部分**（规模小于规划要求） |

**7 项目标：3 达成、3 部分、1 未达成。**

---

## 三、数据层：最严重的缺口（P0）

### 3.1 实测方法对照

TP `Query.php` 的 143 个公开方法，RiseGo 实际提供的：

| 类别 | TP 方法 | RiseGo | 状态 |
|---|---|---|---|
| **基础** | `name/table/field/order/limit/page/alias` | `Table/Field/Order/Limit/Offset` | ⚠️ 缺 `Alias`、`Page` |
| **条件** | `where/whereOr/whereXor/whereIn/whereNotIn/whereNull/whereNotNull/whereLike/whereNotLike/whereBetween/whereNotBetween/whereColumn/whereRaw/whereOrRaw/whereExists/whereNotExists/whereExp/whereTime/whereBetweenTime/whereGroup` | `Where/WhereOr/WhereIn/WhereNull/WhereNotNull/WhereBetween/WhereColumn/WhereRaw/WhereTime/WhereGroup` | ❌ **缺 11 个**（Like 系、Exists 系、BetweenTime 系、WhereXor、WhereExp） |
| **JOIN** | `join/leftJoin/rightJoin/fullJoin` | **无** | ❌ **完全缺失** |
| **聚合** | `count/sum/min/max/avg` | 只有 `Count` | ❌ 缺 4 个 |
| **分组** | `group/having` | **无** | ❌ **完全缺失** |
| **联合** | `union/unionAll` | **无** | ❌ 完全缺失 |
| **其他子句** | `distinct/lock/comment/force/strict/cache` | **无** | ❌ 全部缺失 |
| **写入** | `insert/insertAll/insertGetId/update/delete/setField/setInc/setDec` | `Insert/InsertGetID/Update/Delete` | ⚠️ 缺 `InsertAll/SetField/SetInc/SetDec` |
| **读取** | `find/findOrFail/findOrEmpty/select/selectOrFail/value/column/chunk/cursor` | `Find/Select/Value/Rows` | ❌ 缺 `Column/Chunk/Cursor/FindOrFail` |
| **原生** | `query/execute/raw` | 无（`Conn` 上直接 `Query/Exec`） | ⚠️ 心智不连续 |
| **事务** | `transaction/startTrans/commit/rollback` | `db.Transaction` 有；`Tx` 类型有 | ✅ 基本达成 |
| **调试** | `fetchSql/getLastSql/buildSql` | `ToSQL` | ⚠️ 语义不同（ToSQL 返回 sql+args） |
| **模型关联查询** | `with/withCount/withSum/.../relation/withAttr/withJoin` | `With/WithCount` | ⚠️ 缺 `withSum/Max/Min/Avg/withSearch` |
| **软删除** | `useSoftDelete` | 在 ORM 层实现 | ✅ |
| **JSON** | `json/jsonFieldType` | 未支持 | ❌ |

### 3.2 这说明什么

`db/query.go` 的 `Query` 结构体里**根本没有 `joins` / `groups` / `havings` / `unions` 字段**——这不是"没暴露出来"，是**语法树层面不支持**。要补 JOIN 不是加个方法，而是要改 builder、Grammar、以及 orm 的 SQL 生成路径。

**规划 §9.3 承诺的「链式操作 30+ 同名映射」实际只落地了约 8 个。**

### 3.3 影响面（用真实场景说明）

一个典型的 TP5.1 后台管理页面：

```php
// 用户列表：分页 + 角色名 + 订单数统计 + 搜索
Db::name('user')->alias('u')
  ->leftJoin('role r', 'u.role_id = r.id')
  ->field('u.*, r.name as role_name')
  ->whereLike('u.username', "%{$kw}%")
  ->whereIn('u.status', [1,2])
  ->withCount('orders')
  ->group('u.id')
  ->having('orders_count > 0')
  ->order('u.id desc')
  ->paginate(15);
```

这段代码在 RiseGo 里**一行都写不出来**——`alias`、`leftJoin`、`field 多表`、`whereLike`、`group`、`having` 全缺。

---

## 四、其余各层结论

### 4.1 模型层（G4）：✅ 质量最好的一块

- 7 类关联全部实现，含 `HasManyThrough` / `MorphOne` / `MorphMany`
- 嵌套 `With("posts.comments")` 每层一次 IN，有查询计数断言（真正的防 N+1 测试）
- 脏检查只在有变更时生成 UPDATE
- 获取器/修改器 + 虚拟字段 + `Hidden/Visible/Append` 完整
- 类型转换 `cast:"json,array,datetime,bool"`
- 软删除、时间戳、10 个事件钩子

**唯一遗憾**：查不出 `WithSum/WithMax/WithMin/WithAvg`（规划 §5.6 标 L0），以及**查询范围 scope/search 未实现**（规划 §5.6，ADR 里未降级）。

### 4.2 路由与 HTTP（G2）：⚠️ 骨架好，细节待补

已确认到位：
- radix 树、命名路由 + `URL()` 反查、405/OPTIONS、分组 + 中间件
- 参数合并优先级 `query < body < routeVars` **与 TP 一致**（这是关键的正确性）
- 响应协商 `(any, error)` 全类型

缺失/未验证：
- **`c.Success()` / `c.Error()`（TP 的 dispatch 跳转）不存在** —— `Success` 完全缺失，`Error` 只作为返回 error
- `c.Validate()` 不存在（验证器是独立包，未挂到 Context）
- 表单令牌 `c.Token()/CheckToken()` 不存在
- 多模块自动解析（`/index/user/read`）、伪静态后缀、`url_convert` 未见实现
- 请求缓存 `c.Cache(ttl)`、`IsMobile/IsJson` 等判断方法

### 4.3 模板（G4 的延伸）：❌ 静默错误是隐患

上一轮已详审（见本文件 §六 附录），此处只列结论：**21/24 标签，漏 3 个**（`in/notin/between` 系、`present/defined` 系、`assign`）；**更严重的是三元、算术、`{$Think.get.id}` 静默输出空**。

### 4.4 验证器：⚠️ 72%

36/50+ 规则。缺的是**最常用的几个**：`unique`（查库去重，后台表单必用）、`chs/chsAlpha/chsDash`（中文字段）、`after/before/expire`（日期）、`file/fileExt/fileSize`（上传）、`token`（防重放）、`different`、`requireIf/requireWith`（条件必填）。
`Scene` 有，`Extend`（自定义规则注册）无。

### 4.5 横切组件

| 组件 | 状态 |
|---|---|
| cache | ✅ memory/file/redis + `Increment`；**缺 `Tag`/`Remember`** |
| session | ✅ memory/file/redis；**缺 `Flash`**（TP 的闪存消息，后台提示必备） |
| cookie | ⚠️ 只有 `Get/Set` 基础能力，**缺 `Forever/Delete/签名加密`** |
| upload | ⚠️ `Ext/Open/Save` —— **缺 `Validate(size/ext/mime)`、`HashName`**（安全相关） |
| lang 多语言 | ❌ **完全缺失**（规划 §5.7 标 L0） |
| event 事件总线 | ❌ **完全缺失**（规划 §8.10；模型事件有，全局 Hook 无） |
| 分页 | ✅ JSON + HTML 双输出，窗口分页条，`template.HTML` 类型正确 |
| CLI | 9 个命令；**缺 `make:validate/make:middleware/make:command/clear/version`** |

### 4.6 数据层之外的「规划承诺 vs 实际」

| 规划章节 | 承诺 | 实际 |
|---|---|---|
| §9.4 PG 专项 | `OnConflict`、数组、`WhereAny/WhereAll`、`Estimate` | ❌ 全缺 |
| §9.9 Collection | `Each/Map/Filter/Pluck/Chunk/ToMap` | ❌ 无 Collection 类型 |
| §10 验证器 | 50+ 规则 + 双轨（tag 绑定） | ⚠️ 36 条，无 tag 轨道 |
| §12.1 缓存 | `Tag`/`Remember` | ⚠️ 有 Increment，缺 Tag/Remember |
| §12.4 日志 | 分级 + 按日 + JSON + 慢 SQL | ✅ 前三个有；慢 SQL 告警无 |
| §12.8 调试 | Trace 面板、慢查询、pprof | ⚠️ 调试错误页有；Trace/pprof 无 |

---

## 五、根因分析：为什么会偏这么多

不是执行力问题，是**验收标准被悄悄替换了**。

观察文档演进能看出模式：每个里程碑（M0–M8）的 DoD 都是「交付了什么」，而不是「对照规划矩阵逐行打了勾」。例如：

- M3 的 DoD 写「TP 文档里 40 个查询示例逐条对照」——但实际只对照了单表查询，`Join` 类示例从未进入测试集
- M4 的 DoD 写「N+1 检测生效、预载 SQL 数量符合预期」——都达成了，但没人回头问「关联统计的 `WithSum` 呢」

**这是一种典型的「按能力清单开发、而非按需求矩阵验收」的偏差**：每一块单独看都做完了，合起来看漏了一整片。

第二个原因更实际：**v0.1.0 的定位是「首个可运行版本」**，而非「可迁移版本」。规划 §14 自己也写了「建议第一个可发布版本 v0.1 是 M0+M1+M2+M3」——只是后来把 M4–M8 都塞进来了，却沿用了 v0.1 的验收心态。

---

## 六、建议：怎么补

> **状态更新（2026-12-06）**：下表的 **P0 已全部完成**——`Join/LeftJoin/RightJoin/FullJoin`、
> `Alias`、多表 `Field`、`WhereLike/WhereNotLike/WhereILike/WhereNotIn/WhereNotExists/WhereBetween`
> 全系列、`Group/Having/HavingRaw`、`Sum/Min/Max/Avg`、`Distinct/Lock/Union/UnionAll/Page/When`、
> `Column/Chunk/SetInc/SetDec/InsertAll`、`c.Success/c.Error/c.Result/c.Validate`。
> 全部在真实 PostgreSQL 18 上验证（`db/pgx/query_ext_test.go`、`orm/join_test.go`）。
> **P1/P2 仍待做。**

### 优先级判断

按「不补就无法迁移」排序，而不是按「工作量小」排序。

| 优先级 | 内容 | 理由 | 估工 |
|---|---|---|---|
| **P0** | `Join/LeftJoin` + `Alias` + `Field` 多表 + `WhereLike` 系 | 后台列表页 90% 需要表连接 | 3–4 人日 |
| **P0** | `Group/Having` + `Sum/Min/Max/Avg` | 统计报表刚需；与 Join 共用 builder 改造 | 2–3 人日 |
| **P0** | `Success/Error` dispatcher + `c.Validate` | TP 控制器最常用的三个方法之二 | 2 人日 |
| **P1** | 模板静默错误 → 显式报错（三元/算术/`$Think`） | 静默输出空是最难查的缺陷类型 | 1 人日 |
| **P1** | `unique` 验证规则 + `WhereNotIn/WhereExists` | 后台表单必用 | 2 人日 |
| **P1** | `lang` 多语言 + `event` 事件总线 | 规划 L0，缺失明显 | 2–3 人日 |
| **P2** | `Chunk/Cursor/Collection/InsertAll/SetInc/SetDec` | 批量与大数据量场景 | 2 人日 |
| **P2** | `session.Flash` + `cookie` 完善 + `upload.Validate` | 后台体验与上传安全 | 2 人日 |
| **P2** | 模板剩余 3 标签（`in/between/present/defined/assign`） | 机械工作 | 1 人日 |
| **P3** | 多模块自动解析、伪静态、`url_convert` | 影响 URL 同构（G2） | 3 人日 |

**P0 合计约 8 人日，P1 约 6 人日 —— 两周内可以补到「真的能迁移一个后台项目」。**

### 架构建议（比补功能更重要）

1. **`db.Query` 的 `Query` 结构体要重构为完整的 options 语法树**。现在 `joins/groups/havings/unions` 字段都不存在，逐个加方法会越加越乱。建议一次性把 TP 的 `Builder` 结构（`$options` 数组那套）移植成 Go struct，再让 Grammar 负责各子句的 SQL 片段拼装——这是唯一能一次性补齐 30+ 链式方法的路径。
2. **建立「规划矩阵逐行验收」机制**。把 §5 的对照矩阵做成 `docs/coverage-matrix.md`，每行标注「已实现 / 有意降级 / 未实现」，并让 CI 或 PR 模板强制更新。否则下一次还会漏。
3. **把 DoD 从「交付了什么」改成「对照矩阵哪几行转绿」**。

---

## 附录：模板语法审查结论（详见上一轮）

| 项 | 结论 |
|---|---|
| 分期决策内（第一批 + 第三批 switch/for） | ✅ 全部完成，40+ 测试全绿 |
| 标签覆盖 | 21/24，缺 `in/between` 系、`present/defined` 系、`assign` |
| 🔴 静默错误 | `{$a ? b : c}`、`{$a + $b}`、`{$Think.get.id}`、`volist offset/length/mod/empty` → 编译成根数据取值，**输出空且不报错** |
| 🟢 有意不做 | `{php}`、`{assign}`、自定义标签库、模板编译缓存 |
