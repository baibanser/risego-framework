# 兼容性策略（Compatibility Policy）

> 版本号遵循 [SemVer](https://semver.org/lang/zh-CN/)，变更记录遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)。
> 本文档是框架对用户与贡献者的兼容性承诺，配套工具门禁见文末。

## 1. 公开 API 面的定义

**算公开 API**：

- 模块内所有导出符号：类型、函数、方法、常量、变量
- 包级文档承诺的行为约定（如「Query 写时复制不污染调用方」「链式错误延迟到执行时抛出」）
- 脚手架生成代码对框架 API 的调用形态

**不算公开 API**：

- `internal/` 下的一切（Go 编译器已对模块外隔离）
- `examples/`、`spikes/`、`tools/`（仓库内的应用与工具）
- 显式标注 Experimental 的符号与包（如 `db/grammar/mysql`，ADR-1 口径：可无通知变更）

## 2. v0.x 期规则（当前阶段）

0.x 允许 breaking，但必须同时满足三条：

1. **CHANGELOG 的 `Unreleased` 节加 `### Breaking Changes` 小节**，逐条列出变更与迁移写法（一句话即可，不要求长篇）
2. breaking 尽量**攒批**：集中在少量版本里完成，不做「一次改一个签名」的碎刀
3. 被 break 的用法如果在文档（README / 迁移指南 / 配置参考）里出现过，文档同步更新

## 3. 弃用流程

- 标记格式：`// Deprecated: 一句话说明原因与替代写法`，必须以「Deprecated: 」起段——godoc 渲染、IDE 划删除线都只认这个前缀
- 0.x 期弃用的符号**保留到 1.0** 才移除；1.0 后弃用保留至少一个 minor 版本
- doccheck 门禁：导出符号的注释里提到弃用（deprecated）却没用规范标记，CI 直接失败——弃用没说清等于没弃用

## 4. v1.0 及之后的规则

- 1.0 起：不新增 breaking；移除/改签名只能走 major
- 计划引入 `golang.org/x/exp/apidiff` 做 CI 门禁：每次 release 对照上一个 tag 输出 API diff，未在 CHANGELOG 声明的移除/变更判失败（1.0 后追加，0.x 期不引入，避免 diff 噪音淹没正常迭代）

## 5. 工具门禁速查

| 工具 | 检查内容 | 触发方式 |
|---|---|---|
| `tools/doccheck` | 导出符号有文档注释；弃用必须用 `Deprecated: ` 规范标记 | CI lint + `scripts/check.sh` |
| `tools/depcheck` | 依赖方向：根包 fan-in 白名单 + db 底层纯净 | CI lint + `scripts/check.sh` |
| `scripts/bench-check.sh` | 热路径基准数量级回归：对照 `scripts/bench-baseline.txt`（机器绑定基线，阈值默认 2×） | 发版前复核（本机，CI 噪声大不挂） |
| `CHANGELOG`（人工） | Unreleased 含 Breaking Changes 节（发生 breaking 时） | 发版前复核 |

## 6. 决策依据

- 2026-12-07 系统架构评审 AR3（`docs/risego-architecture-review-v1.0.md`）：v0.2.1 已公开发布，兼容性债务从发布那天开始积累；冻结规则必须在 API 面失控前立起来。
