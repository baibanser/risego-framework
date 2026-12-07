# 配置参考（权威清单）

本文是框架全部配置键的权威清单：键名、类型、默认值、语义。查配置先来这里。

> 原则：配置文件只列「必须改的 + 最常调的」。每个键都有内置默认值，
> 删掉某个键不会报错（脚手架 yaml 里的注释就是为了让你知道能改什么）。

## 加载顺序与覆盖规则

1. `config/*.yaml` 按文件名加载（文件名就是顶层域：`app.yaml` → `app.*`）
2. 真实环境变量 + `.env` 文件覆盖（Boot 末尾 `ApplyEnv("RISE")`）

### 环境变量映射规则

- 裸名或 `RISE_` 前缀都生效：`DATABASE_HOST=...` 或 `RISE_DATABASE_HOST=...`
- 映射规则：点转下划线、全大写 —— `database.pool.max` → `DATABASE_POOL_MAX`
- 类型按 yaml 原值转换（原值是 bool 就按 Go 的 ParseBool 解析）

**⚠️ footgun：环境变量只覆盖 yaml 里已存在的键。** `ApplyEnv` 遍历的是 yaml
配置树——某个键在 yaml 里被注释掉或没写，对应的环境变量会被静默忽略。
唯一例外是 `app.key`（Boot 里显式读 `APP_KEY` 兜底）。所以：
想用环境变量注入某项配置，yaml 里必须保留该键（值留空即可）。

## app — 应用与 URL 约定

| 键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `app.name` | string | 无默认 | 应用名。框架核心不消费，属应用自用元数据（示例里用于欢迎页） |
| `app.env` | string | `local` | `local` / `production`；`production` 下配置写 `debug: true` 会拒绝启动，仅 `rise.WithDebug(true)` 可显式放行 |
| `app.debug` | bool | `true` | 调试模式：错误页带堆栈、模板热更新。`rise.WithDebug(v)` 显式覆盖此键（含生产环境 opt-in） |
| `app.addr` | string | 空 → `Run()` 兜底 `0.0.0.0:8000` | HTTP 监听地址；脚手架 yaml 显式写 `127.0.0.1:8000` |
| `app.server_read_timeout` | duration | `30s` | HTTP Server 读超时（含 body）；显式设 0 关闭 |
| `app.server_write_timeout` | duration | `60s` | HTTP Server 写超时；显式设 0 关闭 |
| `app.server_idle_timeout` | duration | `120s` | 空闲连接超时；显式设 0 关闭 |
| `app.server_max_header_bytes` | int | `http.DefaultMaxHeaderBytes`（1MB） | 请求头大小上限 |
| `app.key` | string | 空 | Cookie 签名密钥（HMAC-SHA256）。环境变量 `APP_KEY` 兜底。≥32 字节才允许签名，未配置则不签名并告警 |
| `app.trace` | bool | `false` | 底部 Trace 面板：true 且 debug 时 Boot 自动挂载（需 blank import trace 包） |
| `app.url_html_suffix` | string/bool | `"html"` | 伪静态后缀三态：`"html"`（可 `"html|shtml"`）只认指定后缀；`""` 任意后缀；`false` 禁止伪静态 |
| `app.url_convert` | bool | `true` | URL 大小写转换：`/user_info` → 控制器 `UserInfo` |
| `app.app_multi_module` | bool | `true` | 多模块解析：`/index/user/read` → `app/index` 模块 |
| `app.default_module` | string | `index` | 默认模块 |
| `app.default_controller` | string | `Index` | 默认控制器 |
| `app.default_action` | string | `index` | 默认操作 |
| `app.deny_module_list` | []string | `["common"]` | 禁止 URL 直达的模块 |
| `app.trusted_proxies` | []string | 空 | 可信代理网段（IP/CIDR 列表）。配置后 `c.IP()` 仅在直连地址可信时解析 X-Forwarded-For（取右起第一个不可信跳）；未配置只信 RemoteAddr。nginx 反代部署需把代理网段写进来 |
| `app.max_body_bytes` | int | `8388608`（8MB） | JSON 请求体大小上限，超限在参数解析时报错（不再静默截断） |
| `app.empty_controller` | — | — | **预留未消费**（url.go 声明，未接线） |
| `app.url_route_must` | — | — | **预留未消费** |
| `app.url_common_param` | — | — | **预留未消费** |

## log — 日志

| 键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `log.level` | string | `info` | `debug` `info` `warning` `error` |
| `log.json` | bool | `false` | true 时输出结构化 JSON 行（生产推荐） |

## database — PostgreSQL

| 键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `database.dsn` | string | 空 | 整串连接串，配置后忽略 host/port 等分项。`postgres://user:pass@host/db?sslmode=require` |
| `database.host` | string | 空（必填其一） | 分项建 DSN 时必填，否则启动报错 |
| `database.port` | int | `5432` | |
| `database.database` | string | 空 | 库名 |
| `database.username` | string | `postgres` | |
| `database.password` | string | 空 | |
| `database.sslmode` | string | `disable` | TLS 模式（pgx.DSN 变参透传）。默认 disable 保持既有行为；**生产跨网段连接强烈建议 `require` 或 `verify-full`** |
| `database.schema` | string | 空 | search_path，留空用服务端默认（public） |
| `database.pool.max` | int | `20` | 最大连接数 |
| `database.pool.min` | int | `2` | 最小保持连接 |
| `database.pool.max_lifetime` | duration | `0`（不限） | 连接最长寿命 |
| `database.pool.max_idle_time` | duration | `0`（不限） | 空闲连接保留时间 |
| `database.slow_threshold` | duration | `200ms` | 慢 SQL 告警阈值，`0` 关闭。**不影响 SQL 观测转发**（Trace 面板始终收集） |
| `database.log_sql` | bool | `false` | 完整 SQL 原文开关，同时驱动两处：日志附全文 + Trace 面板显示原文（隐私敏感，排查时临时开） |

连接是延迟建立的：Boot 不碰数据库，首库错误在第一次 `app.DB()` 时暴露。

## cache — 缓存

| 键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `cache.driver` | string | `memory` | `memory` / `file` / `redis` |
| `cache.dir` | string | `runtime/cache` | file 驱动的存储目录 |
| `cache.redis.addr` | string | `127.0.0.1:6379` | |
| `cache.redis.password` | string | 空 | |
| `cache.redis.db` | int | `0` | |
| `cache.redis.prefix` | string | `risego:` | 键前缀，多应用共用 Redis 时区分 |

## session — 会话

| 键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `session.driver` | string | `file` | `memory` / `file` / `redis` |
| `session.dir` | string | `runtime/session` | file 驱动目录 |
| `session.ttl` | duration | 2h（`session.DefaultTTL`） | 会话有效期 |
| `session.cookie` | string | `RISE_SESSION` | 会话 Cookie 名 |
| `session.path` | string | `/` | 会话 Cookie 路径 |
| `session.secure` | bool | `false` | Secure 标记（HTTPS 站点开） |
| `session.max_entries` | int | `100000`（`session.DefaultMaxEntries`） | memory 驱动条目上限：满载先清过期、再按过期时间驱逐最早到期条目，防匿名请求堆积会话打爆内存；显式设 0 表示不限制 |
| `session.redis.*` | — | 同 cache.redis | redis 驱动连接参数；`db` 未设时回退 `cache.redis.db` |

## view — 模板

| 键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `view.dir` | string | `view` | 模板目录（相对项目根） |

## lang — 多语言

| 键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `lang.dir` | string | `lang` | 语言包目录。目录不存在时静默跳过（只用中文可以不建） |
| `lang.default` | string | `zh-cn` | 默认语言兼回退语言 |

语言包按文件名识别 locale：`lang/zh-cn.yaml` → zh-cn，
`zh-cn_admin.yaml` → zh-cn 的 admin 范围文件。

## cookie — 签名 Cookie 全局默认

`c.SetCookie` 的默认参数（签名密钥来自 `app.key`，见上）：

| 键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `cookie.path` | string | `/` | |
| `cookie.domain` | string | 空（仅当前域） | |
| `cookie.secure` | bool | `false` | |
| `cookie.samesite` | string | `lax` | `lax` / `strict` / `none` |

## 环境变量速查

| 变量 | 对应键 | 备注 |
|---|---|---|
| `APP_DEBUG` | `app.debug` | |
| `APP_ENV` | `app.env` | |
| `APP_KEY` | `app.key` | **例外键**：yaml 未写 `key:` 时 Boot 显式兜底 |
| `DATABASE_DSN` | `database.dsn` | yaml 须保留 `dsn:` 键 |
| `DATABASE_HOST/PORT/DATABASE/USERNAME/PASSWORD` | 同名分项 | yaml 须保留对应键 |

其余键一律按映射规则：`RISE_` + 点转下划线全大写。
