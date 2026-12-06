# 安全策略

## 支持范围

框架处于 v0.x 阶段，只对**最新 minor 版本**提供安全修复。发布 v1.0 后会同时对最近两个 minor 提供修复。

## 报告漏洞

**请不要开公开 issue。**

通过 GitHub 的 [Private vulnerability reporting](https://github.com/baibanser/risego-framework/security/advisories/new) 提交，或在仓库 Security 标签页选择 "Report a vulnerability"。

请包含：

- 受影响的版本或 commit
- 复现步骤（最小可运行片段最好）
- 影响面（能读到什么/能执行什么）
- 如果你有修复思路，一并说明

## 响应

| 阶段 | 目标时间 |
|---|---|
| 确认收到 | 3 个工作日内 |
| 初步评估（是否成立、严重程度） | 7 个工作日内 |
| 修复版本 | 视严重程度，高危优先 |

修复发布后会在 release notes 里署名致谢（除非你希望匿名）。

## 已知的设计边界

以下**不属于漏洞**，是明确的设计选择：

- `{$var|raw}` 与 `template.HTML` 不转义——这是显式声明的信任边界，用户输入不应走这两条路径。
- 模板里没有 `{php}` 标签——模板中执行任意代码是安全隐患，不做。
- 上传的文件名只取 `Base`（`../../etc/passwd` → `passwd`），但对**文件内容**不做嗅探：扩展名白名单不能阻止 ".png 其实是 PHP" 这类攻击。部署时请确保上传目录不可执行。
- 会话 Cookie 默认 `HttpOnly`；`Secure` 需要 HTTPS 环境自行开启（`session.secure: true`）。
