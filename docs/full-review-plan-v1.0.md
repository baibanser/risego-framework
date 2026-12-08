# RiseGo 框架全量审查规划 v1.0

> 状态：基线已确立（2026-12-08）
> 用途：跨会话审查执行基线。每完成一条轨道，在 §五 进度表登记状态与产出链接。
> 约束：审查阶段**只读不改**；验证疑点用临时测试文件（仓库外或明确标注），审完即删；修复经用户确认优先级后另开批次。

## 一、总原则

- **七维透镜**（每个模块统一过一遍）：
  1. 功能正确性
  2. 完善度 / 能力缺口
  3. TP 5.1 兼容对照（随查 `../tp5/` 源码）
  4. 性能（热路径分配，对照 `scripts/bench-check.sh` 基线）
  5. 安全（注入、XSS、路径拼接、权限属性）
  6. 并发（`-race`、pooled Context 跨请求污染、历史竞态事故回归）
  7. 文档 / 注释与实现一致性
- **问题分级**：
  - P0 缺陷（错行为 / 数据风险）
  - P1 应修
  - P2 待议（涉及取舍，交用户裁决）
  - O 优化项
- **利用存量情报**：工程档案 `project-engineering-file.md` §6/§7（AR5/AR6/X2/X3）、`risego-plan-v1.0.md` §21 ADR 全集、`coverage-matrix.md` 作为审查输入，避免重复发现。

## 二、审查范围盘点（2026-12-08 实测）

根包 12 个非测试文件 ~7,500 行；20 个子包 ~18,000 行（不含测试）；合计约 25,000 行非测试 Go 代码。

| 轨道 | 模块 | 规模（非测试） |
|---|---|---|
| T1 路由 | internal/radix + app.go 路由段 + group.go + url.go + dispatch.go + internal/routegen | ~1,600 |
| T2 HTTP 核心 | ✅ 完成 | pooled Context reset 12 字段全核对（无残留，最高风险点排除）；flusher 契约四项落实；坐实修复 6 项（C1 Session 池外 panic P1、C3 域名 Route 裸崩溃、C4 域名幻影、R1a Content-Type 覆盖、D4 泛二级吃裸域、A1 Abort 多参数），见 §三 T2；行为变更 2 处（裸域域名语义、Content-Type 优先级） | 已随审随修（2026-12-08），check.sh 11 项全绿 |
| T3 横切 | config + container + event + lang + log + trace + exception | ~2,270 |
| T4 会话缓存 | session + cache（含 flash） | ~1,700 |
| T5 HTTP 组件 | http/binding + cookie + csrf + upload + reqcache + pprof + internal/token | ~1,335 |
| T6 数据层 | db + orm + paginate | ~8,390 |
| T7 视图模板 | view/thinktpl | ~3,050 |
| T8 校验 | validate | ~1,300 |
| T9 工具链 | console + cmd/rise + scaffold + tools/* + scripts | ~2,300 |
| T10 收口 | examples + 文档一致性 + 测试覆盖对照 | — |

## 三、轨道详情与重点

### T1 路由子系统

范围：`internal/radix/tree.go`(157)、app.go 注册/入口/Route/Alias/URL 段、`group.go`(94)、`url.go`(415)、`dispatch.go`(246)、`internal/routegen`(529)、alias 机制（~140 行）。

预扫疑点（R0 已建，待逐个验证）：

| # | 疑点 | 初步判断 |
|---|---|---|
| Y1 | `radix/tree.go` 包注释承诺「M2 压缩前缀树 + 正则约束 + 可选变量 [:name]」，实际仍是段切分树，三者均未实现 | 文档漂移或承诺未兑现，对照 coverage-matrix |
| Y2 | 同位置参数段重名：`/user/:id` 与 `/user/:uid` 后注册者静默失效（`cur.param==nil` 才记 key） | 疑似 bug |
| Y3 | 重复注册静默覆盖：`tree.Add` 覆盖 handler 但 `a.routes` 仍追加 → `Routes()` 幻影路由、`URL(name)` 命中歧义 | 疑似 bug |
| Y4 | 空路径段：`nextSeg` 空 seg 被当作路径结束 → `//user`、`/user//list` 匹配异常，`//` 可能命中根路由 | 疑似 bug |
| Y5 | Group 嵌套 slice 别名：`child.mw` 与父 `g.mw` 共享底层数组，父子交替 Use 时后续注册路由可能拿到被覆盖的中间件 | 疑似 bug，需构造用例 |
| Y6 | `wrapHandler` 每请求每中间件分配一次 `next` 闭包 | 热路径分配，优化项（对照 bench 基线） |
| Y7 | HEAD 请求是否自动回退 GET handler 待核实 | 待查 |
| Y8 | 无注册期冲突检测/报错机制 | 设计缺失 |

批次：R1 匹配内核（Y2/Y3/Y4）→ R2 注册与分组（Y3/Y5/Y6/Y8）→ R3 请求入口（Y7、405 Allow、Miss）→ R4 Alias 机制 → R5 URL 生成（对照 tp5 `url()`）→ R6 跳转页与 routegen（safeJumpURL 复核）→ R7 文档一致性与覆盖收口（Y1）。

#### R1 审查记录（2026-12-08 完成）

验证方式：临时测试（内核级 + 端到端 httptest），已验证已删，仓库恢复干净。

**疑点裁决**：

| # | 裁决 | 证据 |
|---|---|---|
| Y2 | ✅ 坐实（P1） | `/user/:id` 后注册 `/user/:uid`，`cur.param` 已存在导致 paramKey 不更新，请求 vars 永远是 `{id:...}`，第二个参数名静默丢失 |
| Y3 | ✅ 坐实（P1） | 内核 `tree.Add` 静默覆盖（void 签名无检测）；App 层 `a.routes` 照常追加 → `Routes()` 对 1 条路径返回 2 条幻影记录，`URL("dup")`/`URL("dup2")` 均反查成功 |
| Y4 | ✅ 坐实（**P0**） | `normalizeRequestPath` 不清洗空段，`nextSeg` 空 seg 被当作路径结束。端到端实测：`GET //user` → 200 返回 `/` 的内容；`GET /user//list` → 200 **错路由**返回 `/user` 的内容；`Allowed("//user")` 返回 `[GET]` → 405 误判。错路由执行的是目标路由自身的完整中间件链，无鉴权绕过，但属明确错误行为 + reqcache 场景有污染隐患 |

**R1 附加发现**：

- F1（P2）：`Allowed` 只按精确路径回溯，不考虑参数段替代路径 → Allow 头可能不完整（如 `GET /user/list` + `POST /user/:id` 下，`PUT /user/list` 的 405 Allow 只含 GET）
- F2（O）：尾斜杠 `/user/` 容忍匹配 `/user`——行为合理但无测试锚定、无文档说明，属未定义行为
- F3（P1）：`internal/radix` 包**零测试文件**，内核完全靠 root 包 route_test 间接覆盖；Y2/Y4 这类内核缺陷正是因此漏网
- F4（并入 Y1，R7 处理）：包注释承诺的压缩树/正则约束/可选变量均未实现
- F5（观察）：walk 回溯时 vars 恢复逻辑（prev/had）实现正确；Match 无参数路径零分配达成
- F6（R3 待查联动）：空段路径 `//common/x` 会绕过 `deniedByFirstSegment` 的首段判定（first 取到空串），虽然最终错路由到 `/` 不会触达 common 路由，但 deny 判定与匹配语义需在修复时统一考虑

#### R2 审查记录（2026-12-08 完成）

范围：app.go 注册段（New/Use/Get…/add/Miss/Route/Name）+ group.go 全量。验证方式同 R1（临时测试已删）。

**疑点裁决**：

| # | 裁决 | 证据 |
|---|---|---|
| Y5 | ✅ 坐实（**P0**） | Group 嵌套时 `child.mw` 与父 `g.mw` 共享底层数组。实测触发链：顺序三次 `Use`（len3 cap4 富余）→ `child.Use(D)` 写共享 idx3 → 父 `Use(E)` 覆盖 idx3 → 之后注册的子路由中间件链变 `[A B C E]`，**D 静默丢失**。最坏情形：child.Use(Auth) 被父后续 Use 顶掉 → 子路由裸奔无鉴权。对照场景：变参单次 Use（cap==len）不触发 |
| Y6 | ✅ 坐实（O 优化项） | AllocsPerRun 实测：每中间件每请求稳定 +3 次分配（next 闭包 + 捕获变量），3 个中间件 30 allocs/req、6 个 39（基线 21）。热路径分配，对照 bench-check 基线评估是否值得优化 |
| Y8 | ✅ 坐实（P2） | 两层证据：① `App.add` 无重复注册检测（R1 已证内核静默覆盖）② `Route.Name` 重复命名时 `names[name]=idx` 后者静默覆盖前者，`URL()` 反查无告警 |

**R2 附加发现**：

- F7（P2）：`Alias` 有成环 panic 检测（正面），但 `Name` 冲突、路由冲突、参数段冲突三类注册期冲突均无检测——建议统一在注册期 fail-fast
- F8（正面）：注册期/运行期边界在注释中明确声明（Use/Get/Alias/Miss 仅限 Serve 前），并发模型有意不加锁，自洽
- F9（正面）：Group 前缀无斜杠/带尾斜杠、嵌套前缀拼接均正确（app.add 兜底补 `/`）

#### R3 审查记录（2026-12-08 完成）

范围：ServeHTTP 入口段、serve()、invoke、methodNotAllowed、Miss、normalizeRequestPath/deniedByFirstSegment 联动。验证方式同前（临时测试已删）。

**疑点裁决**：

| # | 裁决 | 证据 |
|---|---|---|
| Y7 | ✅ 坐实（P1） | HEAD 全线失效且两处表现不一致：① 显式 GET 路由 `HEAD /user` → 405（HTTP 语义应 200）② 多模块解析路径 `HEAD /index/user/read` → 404——moduleHandler 第 371 行把 HEAD 排除在 GET 兜底之外（`method != http.MethodHead`），注释写的「HEAD 兼容」实际效果相反，HEAD 既无显式回退也无模块兜底 |
| Miss | ✅ 正常 | Miss 兜底正确触发，Abort 状态码与自定义消息均生效 |
| F6 | ✅ 坐实（并入 Y4 修复面） | 默认配置（multiModule 开、deny ["common"]）实测：`/common/secret` → 404 deny 生效；`//common/secret` → 200 **命中根路由**（deny 判定取到空段）。未触达 SECRET 路由，无严重升级，但 deny 语义与匹配语义不一致是 Y4 的另一表现，修复时统一处理 |

**R3 附加发现**：

- F10（P2）：405 响应恒为 JSON（`methodNotAllowed`），浏览器请求（Accept: text/html）也拿 JSON——TP 行为是错误页，涉及 Negotiate 一致性，待议 → **已落地迁移版（2026-12-08）**：405 内容协商，浏览器（text/html）拿 HTML 错误页（含路径/方法/Allow，风格对齐 exception 调试页），API/AJAX 仍 JSON；OPTIONS 204+Allow 不变；Any 路由的 OPTIONS 落业务 action 维持现状（自动拦截破坏 CORS 预检，裁决登记）
- F11（O）：HEAD 405 时框架仍写 45 字节 body（真机 net/http 会丢弃，无功能影响，浪费写出）
- F12（正面）：serve() 的 panic 兜底/flusher defer 次序/writeTracker 防重渲染/commitSession 先于写出的顺序全部正确；ErrResponseWritten 中断路径闭环
- F13（Y6 优化路径落地建议）：`invoke` 的全局中间件链每请求只分配 1 个闭包（idx 递进复用 next），而 group 的 wrapHandler 每中间件 1 个——Y6 修复可直接把 group 链统一到 invoke 式循环，每请求省 N-1 次分配

#### R4 审查记录（2026-12-08 完成）

范围：Alias/resolveAlias/matchAlias/compileAlias/normalizeAliasPath/splitAliasSegs + alias_test.go 覆盖面。验证方式同前（临时测试已删）。

**坐实问题**（alias_test 现有 6 个用例覆盖链式/顺序/成环，以下均为测试空白区）：

| # | 级别 | 问题 | 证据 |
|---|---|---|---|
| A1 | P1 | **参数化别名重注册残留**：`a.alias` map 覆盖了，但 `aliasBySegs` 桶里旧 compiledAlias 不清理且注册序在前 → 重注册后请求仍走旧目标 | Alias("/a/:id","/posts/:id") 后改指 "/other/:id"，GET /a/5 仍返回 post:5 |
| A2 | P1 | **尾斜杠绕过静态别名**：请求 "/articles/" 的精确 map 查找 miss，段切分后桶内无 len1 静态别名 → 别名失效 404；无斜杠 "/articles" 正常 200 | 同一路由 /articles 与 /articles/ 行为分叉 |
| A3 | P2 | **别名与目标参数数不匹配静默出错**：alias 两参数 target 一参数 → 多余捕获静默丢弃（返回 b:1）；alias 一参数 target 两参数 → 字面记号 ":z" 残留进路由层当参数值（返回 c:1::z） | 均无注册期校验 |
| A4 | P2 | **根路径别名失效**：normalizeAliasPath("/") → ""，精确匹配键 "" 永不命中请求 "/" | Alias("/","/posts") 后 GET / 仍 404 |
| A5 | 观察 | **空段在别名层被折叠**：splitAliasSegs Trim 掉全部斜杠 → "//a/5" 宽容命中别名 "/a/:id" 返回 200；同路径在路由层是 Y4 错路由/404——两层语义不一致，Y4 修复时统一裁决 | — |
| A6 | P2 | **同桶参数别名冲突首者静默获胜**（Y2 家族）：/x/:id 与 /x/:uid 同段数桶按注册序，后者永不生效，无检测 | — |

**正面**：成环 panic 检测正确；链式解析有运行期兜底上界；静态别名优先于参数别名（精确 map 快路径）；别名解析在 deny 判定之前——顺序合理；P2 红线（请求期零切分）落实到位。

#### R5 审查记录（2026-12-08 完成）

范围：url.go 全量（stripSuffix/parseModulePath/splitPath/sanitizeSegment/moduleRoutePath/urlPolicy）+ App.URL() 命名路由反查 + url_test.go 覆盖面对照 tp5 `url()` 助手行为。

**坐实问题**：

| # | 级别 | 问题 | 证据 |
|---|---|---|---|
| U1 | P1 | **URL() 生成与路由匹配往返断裂**：参数值经 `url.PathEscape` 含斜杠时生成 `/file/a%2Fb`，但请求侧 `r.URL.Path` 已解码为 `/file/a/b` 按两段匹配 → 404。框架自己生成的地址自己路由不到 | 实测 URL(file.show, "a/b") 回访 404 |
| U2 | P2 | 同名参数段重复（/x/:id/:id）注册期无检测，反查静默返回空串（Y8 家族） | — |
| U3 | O | 非标量参数值进查询串产出 Go 语法垃圾（`ids=[1 2]` → `ids=%5B1+2%5D`），无告警 | — |

**观察与正面**：

- U5 实测往返 OK：空格/中文/百分号转义正确；`&` 不被 PathEscape 转义但路径段内无歧义，无害
- 命名根路由反查正确（"/"）
- stripSuffix 三态语义、`/a.b/c` 中间点防误判、参数值含点（report.pdf.html）均有测试锚定
- 多模块解析覆盖优秀：三态后缀、deny、消毒（`..`/null 字节/标签）、默认组合、url_convert 双态、真实方法优先回归（P4）共 17 个用例
- TP 兼容差异（待议 P2）：TP 的 `url('user/read')` 模块寻址式反查未提供（本框架 URL() 仅支持命名路由）——迁移影响面在 R6 routegen 与 T10 migration-guide 对照时统一评估 → **已落地迁移版（2026-12-08）**：URL() 斜杠形式走模块寻址（TP Url::parseUrl 生成侧宽松语义），带参数按 pathinfo 风格补默认模块前缀（pathinfo 参数依赖 moduleHandler 注入，round-trip 测试锚定）；点分名优先且未注册仍空串；migration-guide §2.2 已更新

#### R6 审查记录（2026-12-08 完成）

范围：dispatch.go 跳转页（success/error/result、safeJumpURL、dispatch 模板）+ internal/routegen（Scan/Generate/Write）+ dispatch_test.go 覆盖面。验证方式同前（临时测试已删）。

**坐实问题**：

| # | 级别 | 问题 | 证据 |
|---|---|---|---|
| D2 | P2 | **协议相对 Referer 放行跳外域**：safeJumpURL 只拦 scheme，`//evil.example.com` 的 Scheme=="" 被当相对地址放行 → 成功跳转（url 空时回退 Referer）可被引到任意外域。代码注释只考虑了「不执行脚本」，漏了「跨域导航」这个钓鱼向量 | 实测 AJAX 返回 `"url":"//evil.example.com/phish"`。修复建议：Scheme=="" 且以 `//` 开头按跨域处理 |
| D5 | P2 | `Success("ok", 2, "/user")` 参数序笔误：string 非 i==0 静默丢失 → url 为空回退 Referer。TP 固定签名迁移常见笔误，无告警 | 实测 url 为 "" |
| G1 | P2 | **routegen 非约定布局产出断链 import**：控制器直置 `app/controller/` 时 pkgPath 算成 `demo/app/app/controller`（双 app）且 module 误判 "controller"——生成代码编译失败但报错不指向根因 | 实测 Scan 输出。建议：非 `app/<module>/controller/` 布局直接报清晰错误 |

**安全复核通过**：msg 经 html/template 上下文转义（`<img onerror>` 实测不透出）；`javascript:` Referer 在 JSON 与页面双分支均被拦（有既有测试锚定）；URLJS 经 json.Marshal 防 U+2028 断行；wait 负数钳 0。

**routegen 观察**：

- 生成路由一律 `Any`（TP 语义，注释明确）→ 与 Y7 修复无冲突（Any 天然支持 HEAD），但 OPTIONS 会落到业务 action 而非 204+Allow（与 F10 同族，待议）
- 生成名与手写路由名冲突仍走 names map 静默覆盖（Y8 家族）
- 正面：rise:ignore 标注、构造函数发现、format.Source 保证可编译、DO NOT EDIT 头、多模块 import 别名防冲突——工具链质量整体扎实
- dispatch_test 覆盖 JSON/HTML/error/URL 转义/script Referer 五类主路径，D2/D5 为空白区

#### R7 审查记录（2026-12-08 完成，T1 关闭）

**Y1 裁决**：三项承诺全部未兑现——压缩树未做（仍是段切分树）、正则约束无（参数吞任意段，实测 `/user/not-a-number` 命中）、可选变量 `[:name]` **完全不可用**（注册成字面静态段，仅字面 URL `/user/[:id]/posts` 命中，TP 语义请求 404）。连带发现 **coverage-matrix.md 第 213 行虚标**：「变量规则 `:name` / `[:name]` ✅」——`[:name]` 实为死配置。radix 包注释属于内部承诺漂移（P2），coverage-matrix 虚标属用户可见的错误能力声明（P1，必须修正）。

---

## T1 路由子系统全轨汇总（终版分级清单）

### P0（2 项）

| # | 问题 | 修复方向 |
|---|---|---|
| Y4 | 空段错路由：`//user` 命中 `/`、`/user//list` 执行 `/user` handler；`Allowed` 405 误判；`//common/x` 绕过 deny 首段判定 | `nextSeg` 空 seg 视为不匹配（不提前终止）；修复时统一裁决 F2 尾斜杠、A5 别名层折叠、F6 deny 联动 |
| Y5 | Group 嵌套中间件静默覆盖：父 slice 有富余容量时 child.Use 后父 Use 顶掉 child 的中间件，最坏情形子路由鉴权裸奔 | `Group.Group` 构造时 `append([]Middleware(nil), g.mw...)` 值拷贝 |

### P1（7 项）

| # | 问题 | 修复方向 |
|---|---|---|
| Y2 | 同位置参数段重名后注册者静默失效 | 注册期 paramKey 冲突 panic（fail-fast） |
| Y3 | 重复注册静默覆盖 + `Routes()` 幻影记录 + URL 反查双命中 | `App.add` 检测同路径同方法重复，报错或覆盖 routes 记录 |
| Y7 | HEAD 全线失效：显式路由 405、模块路径 404（moduleHandler 注释与实现相反） | Match 层 HEAD→GET 回退 + serve 剥响应体；顺带修 F11 |
| A1 | 参数化别名重注册：map 覆盖但 aliasBySegs 桶残留，旧目标继续生效 | 重注册时按 alias 串清理桶内旧条目 |
| A2 | 尾斜杠绕过静态别名（/articles 200、/articles/ 404） | resolveAlias 前做路径归一（与 Y4 修复统一） |
| U1 | URL() 生成含 `%2F` 的地址回访 404，生成与匹配契约断裂 | 生成侧对含斜杠参数改查询串或分段转义；匹配侧不动 |
| F3 | internal/radix 包零测试文件，内核缺陷漏网主因 | 补内核级测试（可携带 R1–R7 已验证用例） |

> 落地记录（Fix-2，2026-12-08）：P1 七项全部修复——Y2 改为注册期 fail-fast panic；Y3 add() 原地更新；Y7 内核 Match HEAD→GET 回退 + Allowed 补 HEAD + moduleHandler 放开 HEAD 兜底；A1 重注册移除桶内旧条目；A2 matchAlias 补去尾斜杠查找；U1 URL() 对含 / 的参数值返回空串；F3 internal/radix 测试由 8 项扩至 12 项。

### P2（10 项）

Y8 注册期冲突无检测全家桶（路由重复/Name 覆盖/A6 同桶别名/U2 同名参数/G1 手写冲突——建议统一 fail-fast）；F1 Allow 头不含参数段替代路径；A3 别名参数数不匹配静默出错；A4 根路径别名死配置；D2 协议相对 Referer 跳外域；D5 Success 参数序笔误静默丢 url；G1 routegen 非约定布局双 app 断链 import；F10 405 恒 JSON；coverage-matrix `[:name]` 虚标（本批新增）；TP `url('user/read')` 寻址式反查缺失（迁移评估）。

> 落地记录（Fix-3，2026-12-08）：Y8 剩余面（Name 重名 panic）、A3（参数数不匹配 panic）、A4（根路径别名）、D2（协议相对 Referer）、D5（Success 参数位置无关）、G1（routegen 布局校验）与 Y1 文档虚标（coverage-matrix + radix 包注释）已修复；F1（Allow 精确形态语义）、F10（405 内容协商）、TP 寻址式反查三项为设计取舍，补边界注释维持现状，留 T10 统一裁决。

### O（4 项）

Y6/F13 group 链闭包分配统一到 invoke 式（每请求省 N-1 分配）；F2 尾斜杠容忍语义测试锚定；U3 非标量查询值；F11 HEAD 响应写废 body。

### 建议修复批次（待用户裁决后执行）

1. **Fix-1（P0）**：Y4 + Y5，一次修复一次验证，附带空段语义统一设计说明
2. **Fix-2（P1）**：Y2/Y3/Y7/A1/A2/U1 + F3 补测试
3. **Fix-3（P2 打包）**：Y8 fail-fast 统一、A3/A4/D2/D5/G1、coverage-matrix 修正 + radix 注释重写
4. **O 批**：随 bench-check 基线一起评估

### 正面清单（审查确认无需动的）

invoke 全局链单闭包设计、serve() panic/flusher/writeTracker 生命周期、Alias 成环检测、静态别名优先级、url_test 17 用例覆盖、sanitizeSegment 消毒、routegen 工具链主体、deny_module_list 主路径、伪静态三态语义。

### T2 HTTP 核心（pooled Context 为全框架最高风险点）

范围：`context.go`(610)、`response.go`(304)、`bind.go`(157)、`domain.go`(294)、`resource.go`(168)、`errors.go`(64)、app.go 入口段（ServeHTTP/serve/invoke）。

- **Context 复用池 reset 完整性**：全字段逐一核对 reset 清单；ADR-NEW-2（OnResponseFlush 正式化 + trace/reqcache 迁移）后是否仍有跨请求残留。v0.2.0 container 竞态史同类风险。
- OnResponseFlush 契约对照 `flusher_test.go`（FIFO / 错误透传 / 不跨请求残留）。
- Response.Content / ModTime 流式下载（`4d50037` 刚落地）回归审查：Seek 升级 ServeContent、Closer 关闭责任。
- errors.go ↔ exception 错误流转链；ErrorRenderer 注入点。

### T3 横切基础设施

范围：`config`(425)、`container`(291)、`event`(259)、`lang`(359)、`log`(267)、`trace`(546)、`exception`(123)。

- container 并发安全专项（历史竞态随 v0.2.0 发布的事故回归）。
- AR5 exception→root 反向依赖现状评估（depcheck 白名单条目理由复核）。
- trace 与 OnResponseFlush 钩子交互；event Bus 同步/异步语义与 panic 隔离。

### T4 会话与缓存

范围：`session`(836)、`cache`(863)、flash。

- AR6 双 go-redis：`session/store.go:140` vs `cache/redis.go:37` 各自 NewClient，评估共享工厂方案的触发条件是否已到。
- memory store 并发（`memory_race_test.go` 覆盖面核对）；session 固定/过期/滚动续期语义。
- cache tag 失效一致性；codec 边界（大对象、类型往返）。

### T5 HTTP 组件层

范围：`http/binding`(256)、`http/cookie`(209)、`http/csrf`(127)、`http/upload`(433)、`http/reqcache`(207)、`http/pprof`(60)、`internal/token`(43)。

- csrf 与 internal/token 双实现关系；token 一次性语义与并发。
- upload 大小/类型限制、文件名路径拼接（穿越面）、MIME 嗅探。
- cookie 安全属性（Secure/SameSite/签名/Httponly 默认值）；reqcache 回放与响应钩子交互（工程档案已记「缓存回放挂 ResponseFlusher 钩子」教训点）。

### T6 数据层（最大子系统，可拆 db / orm 两批）

范围：`db`(3768)、`orm`(4418)、`paginate`(202)。

- ADR-NEW-1 PG-only 落实完整性（grammar/mysql 实验性标注、README/migration-guide 同步）。
- ADR-05 修订 2：`orm/accessor.go`、`orm/scope.go` 反射路径——元数据表构建时序、map 查找并发安全、reflect.Call 错误面；ToMap 热路径 bench 门禁对照。
- 事务边界：StartTrans 嵌套 / 回滚 / 连接归还；pgx.Conn 生命周期与池化缺失评估。
- cursor 分页边界（`97c8934` 刚交付）；replace 插入（`8d78762`）；where 拼接注入面；conflict/upsert 方言一致性。
- X2（mock 之外真实库执行测试缺口）现状评估。
- 自检红线：查询过滤是否下推 SQL，杜绝全表捞出后应用层过滤。

### T7 视图模板

范围：`view/thinktpl`(3051)。

- D1=B 两阶段模板架构落实核对；自定义标签库（`6267cf0`）扩展点与冲突。
- 模板缓存与热更新语义；编译期/运行期错误呈现。
- 转义上下文覆盖（HTML/JS/CSS/URL）与 XSS 面。

### T8 校验

范围：`validate`(1305) + lang 联动。

- 规则串每请求解析的「接受税」（已注释接受，评估重开代价 vs 收益）。
- unique 规则与 DB 的检查-写入竞态；rules 扩展点 API 一致性；token 规则与 internal/token 对齐。

### T9 工程化工具链

- scaffold 生成的 skeleton 与当前 API 同步性（生成代码必须可直接编译运行）。
- doccheck 弃用标记门禁规则正确性（Deprecated 格式解析、漏报/误报）。
- bench-check 阈值逻辑与 bash 3.2 兼容路径复核；depcheck 白名单条目逐一核对理由。

### T10 全局收口

- `examples/`（basic / blog / shop）三例启动冒烟 + 与当前 API 一致性。
- 文档矛盾扫描：README / migration-guide / compatibility-policy / coverage-matrix 相互对照（含 Y1 radix 包注释）。
- 测试覆盖对照 coverage-matrix，产出缺口清单。
- 工程档案 §6.2 遗留（X2/X3）与 §7 待办逐项清点确认。


## T2 HTTP 核心审查记录（2026-12-08，随审随修）

### 审查面
context.go(610)/response.go(304)/bind.go(157)/domain.go(294)/resource.go(168)/errors.go(64)/app.go 入口与 serve 段。

### 正面结论（七维核对通过）
- **pooled Context reset 完整性（全框架最高风险点）**：12 个字段逐一核对全部覆盖——Request/Writer/app/session/routeVars/values/once/query/body/fileErr/merged/flushers，无跨请求残留；v0.2.0 container 竞态史无重演
- **OnResponseFlush 契约**：FIFO、err 透传、serve defer 保证执行（含 panic 路径，LIFO 声明次序正确）、reset 复用底层数组安全
- **serve() 生命周期**：panic 兜底与 flusher 的 defer 次序、commitSession 先于写出、writeTracker 防重渲染、ErrResponseWritten 中断、域名/默认两路径共用 serve——全部正确
- **XFF 处理**：默认只信 RemoteAddr、trusted_proxies 时「从右往左跳可信跳取第一个不可信」标准算法、非 IP 条目跳过不返回——安全设计到位
- **Negotiate/Download/bind**：类型分支完整、流式 + RFC 5987 文件名编码正确、Bind 反射注册期 fail-fast（签名错启动即 panic）、resource filter 未知动作 panic——方向一致

### 坐实并修复（6 项）
| # | 级别 | 问题 | 修复 |
|---|---|---|---|
| C1 | P1 | 池外 NewContext（未绑 App）调 Session() nil panic | 回退包级惰性默认管理器（对齐 Cache/Config 兜底模式） |
| C3 | P2 | 域名路由 Route.Name/Path/Method 触发 index out of range [-1] | 明确 panic 说明（域名路由不暴露全局命名） |
| C4 | P2 | 域名组内重复注册幻影记录（Y3 同族） | Host.add 原地更新，与 App.add 同规则 |
| R1a | P2 | applyHeader 无条件覆盖显式 Content-Type | 优先级：SetHeader 显式 > ContentType 字段 > 嗅探 |
| D4 | P2 | 泛二级 `*` 吃裸域（TP subDomain 为空时泛匹配跳过） | `len(labels) > 2` 守卫，对齐 TP 语义；行为变更 |
| A1 | O | Abort 只取 msg[0] | fmt.Sprint(msg...) |

### 未坐实
- C2（Resource 撞名 panic 风险）：Y3 去重使同 path 重复注册返回同 idx，Name 幂等放行——行为正确

### 待议差异登记（不修，留 T10）
- 4 段 host（a.b.example.com）下 pan 值语义：RiseGo 取最左段（`*` 占一段的文档化语义），TP 取 subDomain 末段 → **已对齐 TP（2026-12-08）**：泛二级 `*` 的 pan 取 subDomain 末段（host 去掉末两段后的最后一段），倒数第二段为 www 整体跳过；`*.suffix` 形式的 pan（紧邻后缀的段）本就与 TP 泛三级一致，未动
- Bind 撞名静默跳过（保留先注册）vs Resource 撞名 panic（Y8 语义）——两种注册入口的不一致 → **已对齐（2026-12-08）**：Bind 跨路径撞名装配期 panic（同路径动词配对 GetUserInfo+PostUserInfo 豁免，共用名字合法）
- 入口两处短路（空段 404/deny 404）不经 serve → 无 trace 面板记录——设计合理（无中间件执行），已知悉

### 验证
临时验证 5 项（C1/C3/C4/R1a 坐实 + C2 证伪）已删；正式回归 +8（domain_test 2、context_offline_test 新建 2、response_content_type_test 新建 3、TestDomainCatchAll 重写锚定 TP 语义）；全量 -race 绿、check.sh 11 项全绿。

## T3 横切基础设施审查记录（2026-12-08，随审随修）

### 审查面
container(291)/config(425)/event(259)/lang(359)/log(267)/trace(546)/exception(123)。

### 正面结论
- **container 并发安全（历史竞态事故回归核对）**：slot 级 singleflight（认领与放行同一临界区）、先写缓存再 close(done)、panic 路径 releaseOnce 兜底、实例缓存双查——v0.2.0 竞态史无重演。运行期重绑定与进行中解析的陈旧实例竞态登记 CT1（容器定位启动期装配，补注释不改）
- **AR5 exception→root 反向依赖**：挂档受控确认，depcheck 白名单含理由条目
- config ApplyEnv「只覆盖已存在键」防拼错变量创造幽灵配置——设计正确
- event once CAS 先标记再执行防并发双跑；trace Collector request-scoped 防串数据、非 HTML 不缓冲、XSS 转义全覆盖、LogSQL 默认关（安全默认）

### 坐实并修复（6 项）
| # | 级别 | 问题 | 修复 |
|---|---|---|---|
| T-a | P1 | serve panic 恢复 `c.Writer.(*writeTracker)` 断言——被缓冲中间件包裹后必失败，500 页根本不渲染（客户端空 200） | writeTracker 加 Unwrap + writeTrackerOf 沿链穿透查找 |
| T-a2 | P1 | trace flusher 注册在 next() 之后，下游 panic 时注册行被跳过，缓冲错误页永远写不出去 | 注册改 defer（栈展开执行，内层先展开先注册，FIFO 不变） |
| T-c | P2 | trace 大 HTML（>2MB）转 passthrough 时 WriteHeader 未透传 → 真机隐式 200 吞掉显式状态码 | 转直通前透传已缓冲状态码 |
| E1 | P2 | event once 通配监听器触发后按触发名移除（查不到），永久残留 | listener 记录注册名 regName，按注册名移除 |
| C-B | P2 | config.Bool 缺 float64/int64 分支——JSON 数字布尔双向失真 | 数字按 C 惯例非 0 为真；Float 补 int64 |
| L1 | P2 | lang.Clone 共享 packs 但各持一把锁 → 跨实例并发读写竞态 | mu 改共享指针，克隆实例 Set 安全 |

### 登记不改（O/待议）
- CT1：container 运行期重绑定陈旧实例竞态——启动期约定，补注释
- E2：event 通配与精确监听器分组执行，优先级跨组失效——登记
- CT2：config.Get 返回内部 map 引用，调用方可无锁改树——已修（Get 出口深拷贝快照 + Set/Merge 入站防别名，config 热更新前置解除，见 CHANGELOG Unreleased）
- L2：lang replaceVars ":name" 裸子串替换前缀包含误伤——补注释规避
- log JSON 重复 kv 覆盖、无旧文件轮转清理——O 登记
- X1：exception 包零测试 → 已补 render_test.go 6 用例

### 验证
教训：httptest.ResponseRecorder 允许迟到 WriteHeader 覆盖，状态码类断言必须用 httptest.NewServer 真机验证（T-c 因此两轮才坐实）；responseRecorder 内嵌接口类型，内层 Unwrap 不自动提升，必须显式转发。临时验证已删；正式回归 +10；全量 -race 绿、check.sh 11 项全绿。

## T4 会话与缓存审查记录（2026-12-08，随审随修）

### 审查面
session（session.go/store.go/flash.go 836 行）+ cache（cache.go/store.go/redis.go/tag.go/codec.go 863 行）。

### 正面结论
- **session 内存驱动并发语义**：Read 返回副本（map 不越锁边界）、过期升级写锁复查防误删、上限驱逐 min-scan——memory_race_test 覆盖到位
- **Regenerate 轮换语义完整**：旧 ID Commit 时销毁（不留双活窗口）、连轮两次只记第一个旧 ID、轮换强制 dirty 保证重发 Cookie——会话固定防线标准实现
- **commitSession 保守失败**：oldID destroy 失败直接返回错误，不写新记录不发 Cookie
- **cache.Memory 驻留语义**：decoded 驻留省重复解码，只读约定有明确注释；Increment 保留 TTL（限流窗口不复活）
- **tag 装饰器设计**：不改 Store 接口（第三方驱动友好）、索引键前缀隔离、幂等登记、读改写竞态已注释（与 TP 一致）
- **codec 类型标签**：基础类型精确保留，结构体→map 有明确文档

### 坐实并修复（3 项）
| # | 级别 | 问题 | 修复 |
|---|---|---|---|
| S-13 | P1 | session.File/cache.File 原子写用固定 `path+".tmp"`——同键并发写入交错：A rename 移走 B 的内容，B rename ENOENT 报错（**实测 32 路并发 28 路失败**，前端并发 AJAX 常态下文件驱动几乎必炸） | os.CreateTemp 唯一临时文件 + defer Remove，rename 原子性恢复 |
| CF-1 | P2 | cache.File.Increment 用 `Set(key, cur, 0)` 写回——TTL 重置为永不过期（Memory 是保留语义，正是 Memory 注释里的「限流窗口永生键」事故） | 读原条目 Expire 保留写回，三驱动语义对齐 |
| K-2 | P2 | codec 缺 uint8/uint16 分支 → 走 JSON 退化为 float64，类型断言静默失败 | 补 tInt 分支 |

### AR6 评估（挂档项裁决建议）
双 go-redis 连接确认（session/store.go NewRedis 与 cache/redis.go NewRedis 各自 redis.NewClient，两套 RedisOptions 重复类型）。**触发条件（下一个 Redis 能力出现前）已到**——第三个 Redis 能力出现前建共享工厂成本最低。建议：session/cache 各自保留 RedisOptions（配置面不动），底层 client 由共享工厂创建（放哪个包待裁决：新建 internal/redisfactory 或挂 cache 导出）。待用户裁决后单独立项。

### 登记不改（O/待议）
- F-1：session Reflash 是事实 no-op（保留是默认行为），与 Laravel「恢复已读 flash」语义不同且无法实现恢复——补注释澄清
- C-7：cache.File 无过期清扫 janitor（session.File 有 sweep）——过期文件只靠恰好被 Get，O 登记
- C-8：cache.File.Clear 不清 .tmp 残留（修复 S-13 后残留消失，旧 .tmp 仍在）——O 登记
- T-3：tag 索引僵尸键累积（键过期索引不清理）——已有注释权衡，Clear 时会清
- S-14：session Redis/Manager 的 ttl=0 语义（永不过期 vs 默认）——Manager 层默认 2h 兜底，登记

### 验证
临时验证 3 项（CF-1/K-2/S-13 坐实，S-13 数据触目：28/32）已删；正式回归 +4（session 并发 Write 32 路、cache 并发 Set 32 路、Increment TTL 保留、uint8/16 往返）；全量 -race 绿、check.sh 11 项全绿。

## T5 HTTP 组件层审查记录（2026-12-08，随审随修）

### 审查面
binding(256) + cookie(209) + csrf(127) + upload(433) + reqcache(207) + pprof(60) + internal/token(43)，合计 ~2,500 行（含测试）。

### 正面结论
- **CSRF fail-closed**：会话缺失/令牌为空一律判负；安全方法只惰性保活令牌；常量时间比较；表单字段名与会话键同源（internal/token），不存在存取错位
- **CSRF × multipart 通路核对通过**：`Context.initParams` 对 multipart/form-data 走 ParseForm 填充 PostForm——文件上传表单带 `__token__` 可正常校验
- **cookie 签名绑名**：MAC 输入含 Cookie 名（防低敏签名移植到高敏名）+ 常量时间比较 + MaxAge 签名时效校验；RawURL base64 值不与 "|" 分隔符冲突；HTTPOnly 默认 true
- **upload 防线完整**：sanitize 去路径成分与空字节、内容嗅探（512 字节头）、O_EXCL 原子拒绝覆盖、写失败清残片、crypto/rand 随机名
- **reqcache 与框架协作核对**：codec `[]byte` 专用 tBytes 标签，快照跨驱动往返无损；OnResponseFlush FIFO 顺序（reqcache 先收尾回放，trace 后收尾追加面板）；Set-Cookie 不入缓存
- **pprof 设计正确**：独立 mux 不污染 DefaultServeMux，Index 内部转发命名 profile（heap/goroutine 等），默认禁用

### 坐实并修复（5 项）
| # | 级别 | 问题 | 修复 |
|---|---|---|---|
| RC-1 | P1 | reqcache recorder 非 200 状态码丢失：`WriteHeader(非200)` 只记录不透传，bypass 后 `FlushResponse` 提前 return——**实测 418→200**，错误页/重定向全部变 200（含框架 500 错误页经 recorder 的路径） | 非 200 立即透传状态码并标记 BYPASS；`direct()` 补齐超限 bypass 的默认 200 透传；正式回归 2 测（手写 418 + 错误页 500） |
| RC-2 | P2 | 包文档承诺 `X-Rise-Cache: HIT/MISS/BYPASS` 三态，代码只实现 HIT | 未命中 MISS、命中覆盖 HIT、非 200/超限/handler 出错 BYPASS；补 1 测 |
| RC-3 | P2 | pprof 前缀匹配 `/debug/pprof` 过宽，`/debug/pprof-evil` 等无关路径被吞（返回 pprof mux 的 404 并短路路由，排查误导） | 路径边界精确匹配：`p == "/debug/pprof" || HasPrefix(p, "/debug/pprof/")` |
| B-1 | P2 | binding toInt/toBool/toFloat 缺 uint 系分支——cache 解码出的 uint64 绑定到结构体报 "cannot convert"（与 T4 codec K-2 同类缺口） | 补齐 uint/8/16/32/64 分支，补 1 测 |
| U-1 | P2 | upload.StampName 同秒同扩展名生成同名文件，Save 对显式名默认覆盖——静默丢文件 | 加 4 字节 crypto/rand 随机段，测试同步更新并断言两次生成不重名 |

### 登记不改（O/待议）
- CK-O1：cookie.Delete 不透传 per-cookie Option——浏览器删除匹配只看 name+path+domain，Secure/HttpOnly 不参与，风险低
- U-O1：upload `sniff`（validate.go）与 `sniffMime`（upload.go）双实现，前者无 Seek 重置——每次 Open 都是新句柄故均正确，合并属清理项
- B-O1：binding 不支持嵌套结构体/time.Time 字段——报 "unsupported target type" 明确报错，扩展留待需求出现
- RC-O1：reqcache 缓存键含 URI 原始顺序，同参数不同顺序视为不同键——与 TP 一致，登记即可

### 验证
临时验证 1 项（RC-1 坐实，418→200）已删；正式回归 +4（非 200 透传、错误页 500 保真、MISS/HIT 标记、uint 系绑定）；StampName 测试随 U-1 更新；全量测试绿、check.sh 11 项全绿。

## T6 数据层审查记录（2026-12-08，随审随修，分 R1/R2 两批）

### R1：db 包（query/where/exec/conflict/replace/cursor + pgx 驱动 + grammar + instrument/mock）

#### 正面结论
- **注入面防线完整**：操作符双白名单（opAlias/columnOpAlias）、列名 ValidIdent、WhereRaw/Order 明确标注可信输入并提供 OrderSafe 安全通道、IN 空集合恒假不产非法 SQL
- **绝不静默丢条件**：Cond.err/Query.buildErr 延迟统一抛出、子查询失败上抛（NOT EXISTS 恒真隐患已封）、闭包解析失败透传
- **B1 占位符续接修复扎实**：EXISTS/UNION/Raw 三路共享 buildSelectAt 序号续接
- **pgx 驱动质量高**：连接池 + 连通性探测、Transaction defer 回滚 + committed 标记、嵌套事务走 SAVEPOINT、Rollback 容忍 ErrTxClosed、NUMERIC 归一化、observer panic 安全
- **WhereTime/OrderSafe/WhereColumn 校验失败全部 fail-fast**，与「报表静默丢过滤器比报错更糟」立场一致

#### 坐实并修复（4 项）
| # | 级别 | 问题 | 修复 |
|---|---|---|---|
| CF-1 | **P1** | `DoUpdateWhere` 的 op 完全裸拼进 SQL——探针实测 `"= 0; DROP TABLE x; --"` 原样渲染成 `WHERE "counter"."hits" = 0; DROP TABLE x; -- $3`，与框架「拼接位置必须过白名单」立场直接冲突（WhereColumn/OnConflict 列名都有校验，唯独此处没有） | op 走 normalizeOp 白名单并拒绝 IN/BETWEEN/NULL/NOTNULL（与单值签名不符）；**行为变更**：非法 op 记入 buildErr 执行时抛出 |
| RF-1 | P2 | OnConflict 重复声明不去重——Replace 等内部路径在已有声明之上再追加，实测生成 `ON CONFLICT ("date", "channel", "date", "channel")` | OnConflict 内部对已有列去重（同时修复用户连续声明） |
| OBS-1 | P2 | pgx Tx.Query/Exec 不携带 observer——**事务内 SQL 全部漏观测**（慢 SQL 告警、失败记录、trace Sink 对长事务盲区） | Tx 结构携带 observe，StartTrans/Transaction/嵌套事务三层透传，Query/Exec 计时触发；正式回归（含嵌套事务） |
| EXEC-1 | P3 | Update/Delete/incDec/InsertAll 未设置表名时生成 `UPDATE  SET` 这类语句，报数据库难懂的语法错 | 统一补 `table not set` 明确错误，与 buildInsert 对齐 |

#### 登记不改（O/待议）
- EXEC-O1：UPDATE/DELETE 忽略 Alias——PG 的 UPDATE 别名语义特殊（`UPDATE t AS a SET`），条件里引用别名会 invalid entry；现实用法罕见，登记
- RN-O1：renumberPlaceholders 会误伤 Raw 字符串字面量中的 `$N`（如 to_char 的 `'$999'`）——Raw 是可信输入且约定 `$1..$k` 对应参数，注释已在；极端场景登记
- CH-O1：Chunk（OFFSET 翻页）无排序时页界不稳（跳行/重复）——TP 同语义；已在 Chunk 文档补警告，引导用 ChunkByID
- IA-O1：InsertAll 超过绑定参数上限分块后，PG 无 LastInsertID，返回 0——文档已说明「无事务时块间非原子」，ID 语义登记

### R2：orm + paginate（2026-12-08 完成）

范围：orm 全部 17 文件（4,418 行）+ paginate（202 行）。

#### 核对通过
- **meta 缓存体系**：每类型构建一次，运行期只查表；TableNamer/GlobalScoper 启动期反射一次；snake 转换处理 UserID→user_id 边界
- **模型事件 10 钩子**：接口编译期校验；update 先算差异无变化不触发事件（比 TP 更严格，注释已说明）；before_write 后重算差异
- **脏检查**：快照取「可写库形式」（encode 后）而非 Go 值——map/slice 引用类型陷阱已在注释与实现双处理
- **关联预载**：IN 键集按 65535 分块（preloadIn/countByForeign/BelongsToMany.load）；BelongsTo.count 回库验证悬空外键返回 0；withCount 与 preload 软删除口径一致（B5.2 已有回归）
- **聚合注入面**：WithSum/Max/Min/Avg 列名过 validColumnName 白名单 + 方言引号；SUM/AVG numeric 字符串归一化；NULL 组跳过不记 0
- **范围/搜索器**：参数类型 assignable 校验 + 数值宽松转换，静默零值被拦截；搜索器缺方法静默跳过（TP 语义）
- **paginate**：LastPage 溢出安全、Links 候选集法（不遍历百万页）、第 1 页不带分页参数、URL() 对查询串经 url.Values.Encode() 转义

#### 坐实并修复（4 项）
| # | 级别 | 问题 | 修复 |
|---|---|---|---|
| AGG-1 | **P1** | **聚合与写入方法绕过 prepareQuery**——Sum/Min/Max/Avg/Column/SetInc/SetDec 直接走 m.q。探针实测 `Scope("nope").Sum("age")` 静默执行且条件全丢；`.SetInc("age")` 生成**无 WHERE 的全表 UPDATE**（数据事故级）。违反「绝不静默丢条件」立场 | Sum/Min/Max/Avg/Column 走 prepareQuery（含全局范围）；SetInc/SetDec/InsertMap/InsertAllMap 先 checkScopeErr（写入不应用查询范围语义） |
| PAG-1 | P2 | paginate `HTML()` 把 URL（含 Path）未转义拼进 href——探针实测 `?x=` 引号截断属性注入事件处理器。Path 来自 `c.URL.Path`，`%22` 解码后可含引号；WithContext 是公开 API | href 经 template.HTMLEscapeString 转义 |
| CAST-1 | P2 | cast:"bool" 配在非 bool 字段上 **decode/encode 双向 panic**（reflect: SetBool on string Value）——配置错误打穿请求。CastTimestamp 有类型检查，CastBool 漏了 | 双向补 Kind 校验返回明确错误；顺带修复 CastArray 的 []string 分支对非 string 元素 SetString panic |
| TMAP-1 | P2 | **ToMap 丢弃已预载关联**——b.relations 完全没进输出。TP 的 toArray 包含关联，框架对齐立场一贯（虚拟字段都已补齐）；`With("posts").Select()` 后 ToMap 丢 posts | ToMap 输出已预载关联（键=关联名），子模型递归 ToMap，受 hidden/visible 约束；零查询语义保持（只输出已加载的） |

#### 登记不改（O/待议）
- REL-O1：HasManyThrough.load / MorphMany.load / MorphOne.preload / aggregate* 的 WhereIn 未分块（键来自父主键，实际触顶 65535 概率极低；BelongsToMany.load 已分块可作范本）
- REL-O2：BelongsToMany/HasManyThrough 对端/中间表主键硬编码 "id"（对端主键非 id 时需文档说明限制）
- REL-O3：HasOne/BelongsTo preload 未命中缓存 nil 后，惰性 Get() 会二次回查（轻微，语义正确）
- CAST-O1：CastTimestamp encode 不支持 *time.Time 字段（报错信息可再明确）

### T7：view/thinktpl 审查记录（2026-12-08 完成）

范围：compiler / funcs / tags / expr / taglib / extend / engine 共 2,809 行（不含测试）。

#### 核对通过
- **转义架构正确**：编译产物是 html/template 源码，变量经 `get` 取值后由 html/template 上下文转义（HTML/JS/CSS/URL）；不转义只有显式 `|raw` 一个口子（模板作者 opt-out）
- **fail-fast 立场贯彻**：路径非法/系统变量/未知属性/标签不配对全部编译期报错，注释明确「绝不静默生成取空的表达式」
- **注入面**：标签库注册期冲突一次性报出（重名/斜杠开头/缺 Handler）；`loadNamed` 用 Clean+IsAbs 挡路径穿越；`{url}` 拒绝动态路由名；`{token}` 数据缺 `__token__` 时整个输入框不输出（fail-visible）
- **容错分层合理**：判断类函数（is_in/is_between/is_present）类型不匹配返回 false 而非 panic；slice clamp 越界；seq 上限 10000 防死循环；`Get` 缺失路径返回空串对齐 TP
- **extend 继承**：seen 阻断循环继承、嵌套 block 深度计数、多层继承中间层保留未覆盖 block
- **引擎**：Reload 失败保留旧模板（热更新不炸线上）；模板名重复报错

#### 坐实并修复（2 项）
| # | 级别 | 问题 | 修复 |
|---|---|---|---|
| VOL-1 | P3 | volist 的 offset/length 传变量时生成裸 `get . "o"` 表达式——探针实测 Parse 通过（get 被当零参函数）但**渲染必然失败**且报错难懂，违反「编译期大声报错」立场；字面量路径正常 | numberExpr 产物经 wrapExpr 参数级包装（argExprExpr） |
| EMPTY-1 | P3 | volist `empty="$msg"` 原样输出字面文本 `$msg`——TP 支持 empty 传变量 | empty 属性以 $ 开头时编译成取值指令，字面量路径不变 |

#### 登记不改（O/待议）
- ENG-O1：dev 模式每次渲染全量 WalkDir + 重编译所有模板（TP 按文件 mtime 单文件重编译）——开发期性能可接受，量大后可按 mtime 增量
- INC-O1：`{include}` 不支持 TP 的属性传参（file 后的属性作为变量传给子模板）
- LIT-O1：`{/literal}` 闭合匹配只认小写（`{/LITERAL}` 会让剩余全文被当 literal 吞掉）；嵌套 literal 不支持（TP 同）
- DATE-O1：phpLayout 的 `G`（PHP 无前导零小时）映射到 Go "15"（有前导零）；未覆盖 U/W 等冷门 token

### T8：validate 审查记录（2026-12-08 完成）

范围：validate(1,305) + lang 联动。

#### 坐实并修复（3 项：P2×2 / P3×1）
| # | 级别 | 问题 | 修复 |
|---|---|---|---|
| TYPE-1 | **P2** | toRuleList 对未知类型静默返回 nil——`[]any{"require","max:25"}`（JSON 配置加载的常见类型）整个字段校验失效且无任何提示，探针实测空值通过 require | 支持 []any（元素须 string）；其他类型与 nil 规则显式报错 |
| UINT-1 | **P2** | toFloat/ruleInteger/ruleFloat 缺 uint 系分支（第三次同类：codec K-2 → binding B-1 → validate），uint64(42) 过 integer 判负；ruleBoolean 对任意 int 放行（42 也算布尔） | 补 uint 系 + boolean 收紧为 TP 语义 0/1/true/false（行为变更） |
| SCENE-1 | P3 | 场景名拼错时 fields() 静默回落全字段校验，违反 fail-fast 立场 | Check/CheckAll 对未注册场景显式报错（行为变更） |

#### 核对通过
- fail-fast 贯彻（unknown rule / unique 未注入 DB / token 未注入基准显式报错）；token 常量时间对齐 internal/token、空令牌判负不跳过、通过不自动轮换；unique 排除自身语法完整、value 走占位符无注入面；CheckAll 配置错误冒泡（errors.As 区分）；空值跳过语义对齐 TP（requireIf/requireWith/token 例外）；Context.Validate 自动注入；「接受税」复核维持不改（切片逃生口已文档）

#### 登记不改（O/待议）
- unique 检查-写入竞态（TOCTOU）——已在 checkUnique 文档声明需 DB 唯一索引兜底
- ruleDate 只认 `2006-01-02`（完整时间用 dateFormat）；db.Table 不校验表名（代码侧值）；消息硬编码中文不走 lang 包

回归测试 +3。check.sh 11 项全绿。

### T9：工程化工具链审查记录（2026-12-08 完成）

范围：console(499) + cmd/rise(648) + scaffold(346)+skeleton + tools/depcheck(124) + docapi(271) + doccheck(206) + scripts。

#### 坐实并修复（1 项：P3×1）
| # | 级别 | 问题 | 修复 |
|---|---|---|---|
| SK-1 | P3 | skeleton/view/.DS_Store 被 `all:skeleton` 打进 embed——`rise new` 把 macOS 垃圾文件写进每个新项目 | 删除文件 + Create 兜底过滤 .DS_Store/Thumbs.db/desktop.ini（防复发）+ 回归测试断言生成树无垃圾文件 |

#### 核对通过（工具链质量高）
- **skeleton 与当前 API 同步性**：check.sh scaffold 冒烟全链路（new→tidy→build→route:gen→build→make:controller→build）；go 1.27 三处一致；web.go 手写 4 路由全部对应 rise:ignore 方法，与 route:gen 无冲突
- **doccheck 弃用门禁**：与 godoc 行为一致（区分大小写/单空格/代码块内不算标记）
- **docapi 零误报**：反引号内大写 API 名、排除用户约定方法、`\|` 转义
- **depcheck 双规则**：根包 fan-in 封闭白名单（带理由）、db 层零本模块依赖
- **console**：fail-fast 解析（--limt 拼错立刻发现、组合短选项拒绝）、`--` 语义正确
- **bench-check.sh**：min 降噪、bash 3.2 兼容、基线缺失/新增双向检查

#### 登记不改（O/待议）
- doccheck 同目录多包提前 return（Go 不允许目录双包，不可达）；cmdMakeController 与 writeScaffold 有意不合并；Camel("2fa") 生成非法标识符（go build 立刻暴露）；check.sh race+test 重复跑（对齐 ci.yml 惯例）；`-f` 短选项跨子命令歧义（语境各自明确）

回归测试 +1。check.sh 11 项全绿。

### T10：全局收口审查记录（2026-12-08 完成）

#### 基线四项执行结论
1. **examples 冒烟**：basic/blog/shop 三例编译通过；basic 实机启动 200 + JSON 正确。blog/shop 依赖 DB，API 一致性由 depcheck 白名单 + docapi 符号门禁覆盖。
2. **文档矛盾扫描**：Y1 radix 包注释已在 T1 修复；README/migration-guide/compatibility-policy 与现状一致。坐实修复 2 项：
   - **DOC-1 (P3)**：工程档案 §4「代码级遗留 未清（X2/X3）」过期——X1/X2/X3 已于 `4aea3ca` 全部清账，db/pgx 集成测试确认真实 PG 执行。已更新工程档案。
   - **DOC-2 (P3)**：T5-T9 的 4 项行为变更未按 compatibility-policy §2 汇总进 CHANGELOG `### Breaking Changes` 小节。已补齐（含迁移写法）。
3. **测试覆盖对照**：coverage-matrix ❌ 11 项全部带理由，docapi 门禁保证 ✅ 与源码一致；唯一大缺口「结构体 tag 轨道」（矩阵如实标 ❌，未排期）。各轨审查发现的测试缺口均已随审随修补齐。
4. **工程档案 §6.2/§7 清点**：X1/X2/X3 ✅ 已清；§7 待办 1/2/3/5 完成；#4 AR6 见下。

**bench-check 基线比对（本机实测）**：5 项热路径基准全部在基线 ×2.0 阈值内——**T1-T9 全部修复未引入热路径回归**（AGG-1 prepareQuery、observer 透传、ToMap 关联输出等均在门禁覆盖下实证通过）。

#### 用户裁决（2026-12-08）
- **AR6**：session/cache 双 go-redis 连接继续挂档，等第三个 Redis 能力出现再建共享工厂（避免为不存在的需求加间接层）。
- **O 批**：各轨约 30 条 O 项全部维持登记（均有理由注释/文档说明，等真实需求逐项评估）。


## 四、执行顺序与验证手段

```
T1 → T2 → T3 → T4 → T5 → T6 → T7 → T8 → T9 → T10
```

验证手段：

1. `go vet` + `go test -race ./...` 全量基线（审查开始时先确认绿）
2. 各模块针对性临时测试（疑点验证）
3. `./scripts/bench-check.sh` 对照性能疑点
4. `examples` 三例启动冒烟
5. `go run ./tools/depcheck` / `doccheck` 门禁自检
6. `tp5/` 源码随查对照（涉及兼容性行为时）

## 五、进度表（每轨完成后登记）

| 轨道 | 状态 | 产出 | 备注 |
|---|---|---|---|
| T1 路由 | ✅ 完成（R0–R7） | 终版分级清单见 §三 T1 汇总：P0×2、P1×7、P2×10、O×4，附修复批次建议（Fix-1/2/3/O） | **Fix-1 已落地**（2026-12-08）：Y4 + Y5 修复 + 内核测试 + CHANGELOG，check.sh 11 项全绿；**Fix-2 已落地**（2026-12-08）：Y2（注册期 panic）/Y3（add 去重）/Y7（内核 HEAD→GET 回退 + Allow 补 HEAD + moduleHandler 条件）/A1（别名重注册桶清理）/A2（静态别名尾斜杠）/U1（URL 参数含 / 返回空串）+ F3 内核测试扩至 12 项，check.sh 11 项全绿；**Fix-3 已落地**（2026-12-08）：Y8 剩余面（Name 重名 panic）/A3（参数数不匹配 panic）/A4（根路径别名）/D2（协议相对 Referer 拒绝）/D5（string 位置无关）/G1（routegen 约定布局校验）+ Y1 文档修正（radix 包注释 + coverage-matrix 虚标改 ❌），待议项 F1/F10/TP 反查已补边界注释；check.sh 11 项全绿；剩余 O 批（Y6/F2/U3/F11）随 bench-check 评估 |
| T2 HTTP 核心 | 未开始 | — | |
| T3 横切 | ✅ 完成 | container singleflight 核对通过（历史竞态无重演）；AR5 挂档受控；坐实修复 6 项（panic 兜底被缓冲 writer 击穿 P1×2、trace 大响应状态码、event once 通配、config.Bool 数字、lang.Clone 竞态），exception 零测试已补 | 已随审随修（2026-12-08），check.sh 11 项全绿 |
| T4 会话缓存 | ✅ 完成 | AR6 评估：触发条件已到，双 go-redis 连接确认，共享工厂建议待裁决；坐实修复 3 项（文件驱动同键并发写 ENOENT P1——实测 28/32 失败、File.Increment 重置 TTL、codec 缺 uint8/16），见 §三 T4 | 已随审随修（2026-12-08），check.sh 11 项全绿 |
| T5 HTTP 组件 | ✅ 完成 | CSRF fail-closed/cookie 签名绑名/upload 防线/reqcache 协作全部核对通过；坐实修复 5 项（**reqcache 非 200 状态码丢失 P1——实测 418→200**、X-Rise-Cache 三态补齐、pprof 前缀边界、binding uint 分支、StampName 同秒覆盖），见 §三 T5 | 已随审随修（2026-12-08），check.sh 11 项全绿 |
| T6 数据层 | ✅ 完成 | R1（db 包 + pgx 驱动）：注入面防线核对通过；坐实修复 4 项（**DoUpdateWhere op 裸拼可注入 P1**、OnConflict 列重复、事务内 SQL 漏观测、缺表名报错难懂）。R2（orm + paginate）：模型事件/脏检查/关联预载/聚合注入面核对通过；坐实修复 4 项（**聚合方法绕过 prepareQuery——SetInc 全表 UPDATE P1**、paginate href 注入 P2、cast bool panic P2、ToMap 丢关联 P2），见 §三 T6 | R1+R2 已随审随修（2026-12-08），check.sh 11 项全绿 |
| T7 视图模板 | ✅ 完成 | 架构核对通过（编译成 html/template 复用其转义、fail-fast 编译期报错、标签库注册期冲突检查、loadNamed 防路径穿越、extend 循环继承阻断）；坐实修复 2 项（volist 变量 offset/length 裸表达式渲染必炸、empty 不支持变量），见 §三 T7 | 已随审随修（2026-12-08），check.sh 11 项全绿 |
| T8 校验 | ✅ 完成 | fail-fast 贯彻、token 常量时间对齐、CheckAll 配置错误冒泡核对通过；坐实修复 3 项（**[]any 规则静默吞 P2、uint 系判负 + boolean 语义破坏 P2**、场景拼错静默全字段 P3），见 §三 T8 | 已随审随修（2026-12-08），check.sh 11 项全绿 |
| T9 工具链 | ✅ 完成 | scaffold 冒烟（API 同步性）、doccheck 弃用门禁、docapi 零误报、depcheck 双规则、console fail-fast、bench-check 双向检查全部核对通过；坐实修复 1 项（.DS_Store 进 embed P3），见 §三 T9 | 已随审随修（2026-12-08），check.sh 11 项全绿 |
| T10 收口 | ✅ 完成 | examples 三例编译 + basic 实机冒烟 200；文档矛盾扫描坐实修复 2 项（工程档案 X2/X3 状态过期 P3、T5-T9 行为变更未进 Breaking Changes 小节 P3）；coverage-matrix 对照完成（❌ 11 项全带理由，唯一缺口「结构体 tag 轨道」未排期）；X1/X2/X3 已清账核实；**bench-check 本机实测 5 项热路径全部在阈值内——T1-T9 修复零热路径回归**；AR6 裁决继续挂档、O 批维持登记，见 §三 T10 | 已随审随修（2026-12-08），check.sh 11 项全绿 |

## 六、最终产出

一份全量审查报告：

1. 按轨道组织的 P0/P1/P2/O 问题清单（含复现方式与建议修复方向）
2. TP 5.1 兼容性差异总表
3. 测试缺口清单
4. 优化项排序建议（供用户裁决修复优先级）

修复阶段另开批次，不与本审查混做。
