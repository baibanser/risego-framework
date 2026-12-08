# 变更日志

格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，
版本号遵循 [SemVer](https://semver.org/lang/zh-CN/)。

## [Unreleased]

### 新增

- **验证器结构体 tag 轨道（轨道 B）**：`validate.Struct` / `validate.StructAll` /
  `validate.FromStruct` 支持把规则写在结构体 tag 上，规则语法与 TP 风格规则串
  （轨道 A）完全复用——unique 查库、token 令牌、Extend 自定义规则、Message/Label/Scene
  链式配置全部可用。字段键默认取 Go 字段名，带 json tag 时取 json 名（与
  `BindJSON` 负载键对齐）；`label` tag 提供错误提示字段别名；校验顺序按结构体
  声明顺序。嵌入结构体展平（键冲突 fail-fast）；非结构体、nil、未导出字段带
  `validate` tag 等配置错误一律显式报错，不静默跳过。

### Fixed

- **config.Get 泄漏内部树引用（CT2）**：`Get` 命中子树时返回的是配置树内部
  `map[string]any` 的引用，调用方可无锁改树，与并发读写构成数据竞争，也是
  config 热更新的前置阻塞项。现 `Get` 对子树/含 map 的切片返回深拷贝快照
  （标量值零拷贝直传，热路径不受影响）；`Set`/`Merge` 对写入的
  `map[string]any` 与 `[]any` 深拷贝后入树，调用方保留引用再修改不会穿透。
  **行为变更**：此前拿到子树引用并就地修改的代码（本就属未定义行为）不再
  影响配置树。热更新解锁：新建实例重载文件后 `SetDefault` 原子换装即可。
- **空段路径错路由（P0）**：`//user` 会命中 `/` 的 handler、`/user//list` 会执行
  `/user` 的 handler，`Allowed` 同步误报 405，`//common/secret` 还能绕过
  `deny_module_list` 的首段判定。修复分三层：路由内核把「中段空段」与「路径
  消费完」区分开（中段空段一律未命中）；入口 ServeHTTP 对含中段空段的路径
  直接 404——多模块解析的 `splitPath` 会折叠空段把内核的拒绝救回来，必须
  在入口统一拒绝；别名匹配与内核同规则。**行为变更**：`/user//`（双尾斜杠）
  从容忍匹配改为 404，单个尾斜杠 `/user/` 的容忍保持不变。
- **嵌套分组中间件静默覆盖（P0）**：`Group.Group` 创建子分组时与父分组共享
  中间件切片的底层数组，当父 slice 有富余容量时（`append` 增长策略所致），
  「子分组 Use → 父分组 Use」交替会让后写入者覆盖共享槽位——子路由的中间件
  被静默顶掉，最坏情形是子分组加的鉴权中间件丢失（路由裸奔）。现创建子分组
  时对切片值拷贝。触发条件示例：`Use(A); Use(B); Use(C)`（len3 cap4）后
  `child.Use(D)` 再父 `Use(E)`，子路由拿到 `[A,B,C,E]`。

- **路由重复注册产生幻影记录（P1）**：同 method+path 重复注册时内核按覆盖
  语义执行，但 `Routes()` 仍无条件追加——一条路径出现两条记录、按名反查
  命中歧义。现改为原地更新已有条目（保留旧名，名字跟着路径走）。
- **同位置参数段重名静默失效（P1）**：`/user/:id` 与 `/user/:uid` 先后注册
  时，后者的参数名永远取不到值（内核静默保留首个 key）。现注册期 fail-fast
  panic，与别名成环同款处理。**行为变更**：原先静默吞掉的冲突配置会在
  启动时立即暴露。
- **HEAD 请求全线失效（P1）**：显式 GET 路由对 HEAD 返回 405，模块解析
  路径对 HEAD 返回 404。现路由内核在无 HEAD 专属 handler 时自动回退 GET
  （注册了 HEAD handler 时优先），`Allow` 头在存在 GET 时如实包含 HEAD
  （RFC 9110 §9.3.2），多模块兜底不再把 HEAD 排除在外。
- **参数化别名重注册旧目标残留（P1）**：`a.alias` map 直接覆盖，但预编译
  桶只 append 不清理——别名「改指」后旧目标因注册序在前继续生效。现重
  注册时先移除桶内旧条目。
- **尾斜杠绕过静态别名（P1）**：`/articles` 命中别名，`/articles/` 却绕过
  别名直接 404（精确键不含尾斜杠、静态别名不进参数桶）。现补一次去尾
  斜杠查找，与路由内核的尾斜杠容忍语义对齐。
- **URL 生成与路由匹配往返断裂（P1）**：路径参数值含 `/` 时 `URL()` 生成
  `/file/a%2Fb`，而请求侧按解码路径切段匹配必然 404——框架自己生成的
  地址自己路由不到。现对含 `/` 的参数值按「缺失参数」同款约定返回空串，
  让调用方显式降级。**行为变更**：原先产出必死地址，现返回 `""`。
- **路由名重名静默覆盖（P2）**：`.Name()` 重名时 `names[name]` 静默覆盖，
  `URL()` 反查悄悄指向后注册者。现注册期 fail-fast panic（同一 Route 重复
  传同一名字属幂等操作，不算冲突）。**行为变更**：原先静默吞掉，现启动即暴露。
- **别名参数数不匹配静默失真（P2）**：alias 与 target 参数段数量不一致时，
  多余捕获被静默丢弃、或字面 `:z` 记号残留进路由参数值。现注册期 panic。
  **行为变更**：原先「保留记号交给路由层」的未定义行为改为拒绝。
- **根路径别名失效（P2）**：`Alias("/", "/posts")` 被 normalize 剥成空串键，
  永不命中——死配置。现保留根路径键，别名正常生效。
- **协议相对 Referer 跳外域（P2）**：`//evil.example.com` 的 scheme 解析为空
  被当相对地址放行，成功跳转可被引到外域（钓鱼向量）。现按不可信地址拒绝。
- **Success 参数序笔误静默丢 url（P2）**：`Success("ok", 2, "/user")` 中
  string 非 `i==0` 被忽略——TP 固定签名迁移的常见笔误无告警。现 string
  一律视为 url、int 一律视为 wait，与位置无关。
- **routegen 非约定布局产出编译不过的代码（P2）**：控制器不在
  `app/<module>/controller/` 约定布局下时 pkgPath 推导失真（双 app / 丢
  module 段）且报错不指向根因。现 Scan 直接报清晰错误。
- **池外 Context 调 Session() 崩溃（P1）**：`NewContext` 构造（未绑 App）
  的 Context 调 `Session()` 直接 nil pointer panic——同族快捷方法
  （Cache/Config/Lang 等）都有 Default 兜底，唯独它遗漏。现回退进程内
  默认管理器。
- **域名路由 Route 元数据方法裸崩溃（P2）**：`Host.Get(...).Name("x")`
  触发 `index out of range [-1]`。现给出明确 panic 说明（域名路由不暴露
  全局命名），`Path()`/`Method()` 同步防护。
- **域名组内重复注册幻影记录（P2）**：与 App.add 的 Y3 修复同规则，
  重复注册原地更新。
- **显式 Content-Type 被嗅探结果覆盖（P2）**：`SetHeader("Content-Type",
  ...)` 的用户显式设置此前被无条件覆盖。现优先级为显式设置 > ContentType
  字段 > 内容嗅探。**行为变更**：依赖「设置被覆盖」的场景不再发生。
- **泛二级域名 `*` 吃裸域（P2）**：TP 的泛匹配只在 subDomain 非空
  （host ≥ 3 段）时进行，裸域 `example.com` 不参与；此前 RiseGo 的
  `*` 组会命中裸域且把裸域第一段当 pan 子域。现对齐 TP 语义。
  **行为变更**：依赖 `*` 接住裸域流量的部署需为裸域补注册精确组或
  默认路由。
- **Abort 多参数静默丢弃（O）**：`Abort(404, "id=", 42)` 只取第一个
  参数。现按 fmt.Sprint 语义拼接全部参数。
- **panic 兜底在中间件包缓冲 writer 时失效（P1）**：serve 的 panic
  恢复用 `c.Writer.(*writeTracker)` 判断「响应是否已开写」——中间件
  （trace 等）包一层缓冲后断言失败，一律按「已开写」跳过渲染，
  客户端只收到空 200。现沿 Unwrap 链穿透包装层查找 writeTracker。
- **trace 面板 flusher 注册时机（P1）**：注册在 next() 之后，下游
  panic 时注册行被跳过，缓冲的错误页永远写不出去。现改为 defer
  注册——栈展开时也会执行，FIFO 收尾顺序不变。
- **trace 大 HTML 响应状态码丢失（P2）**：缓冲超 2MB 转 passthrough
  时 WriteHeader 未透传，底层第一次 Write 隐式按 200 发头，显式
  201/302 全部丢失。现转直通前先透传已缓冲的状态码。
- **once 通配监听器触发后不移除（P2）**：Fire("user.login") 命中
  注册在 "user.*" 的 once 监听器后按触发名查表移除（查不到），
  监听器永远留在表中。现按注册名移除。
- **config.Bool 数字布尔双向失真（P2）**：JSON 配置 `{"ssl": 1}`
  解析为 float64，Bool 缺 float64/int64 分支——1 读成 default false、
  0 读成 default true。现数字按 C 惯例（非 0 为真）解释。
- **lang.Clone 与原实例并发读写竞态（P2）**：Clone 共享 packs 但
  各持一把锁。现共享同一把 RWMutex，克隆实例上 Set 也是安全的。
- **文件驱动的同键并发写入竞态（P1）**：session.File 与 cache.File
  的原子写都用固定 `path+".tmp"` 临时文件——同一会话/缓存键的并发
  写入交错使用同一 tmp 路径，实测 32 路并发 28 路报 ENOENT（前端
  并发 AJAX 是常态）。现改用 os.CreateTemp 唯一临时文件，rename
  原子性不再依赖共享路径。
- **cache.File.Increment 重置 TTL（P2）**：自增把带过期时间的计数器
  写成永不过期——「限流窗口永远不复位」事故（Memory.Increment 是
  保留语义，三驱动不一致）。现保留原条目的过期时间。
- **cache 编码缺 uint8/uint16 分支（P2）**：这两个类型走 JSON 退化
  为 float64，类型断言静默失败。现按整数精确保留。
- **reqcache 非 200 状态码丢失（P1）**：响应缓存 recorder 对非 200
  只记录不透传，bypass 后收尾钩子直接返回——错误页、重定向、418
  全部以 200 状态发出（实测坐实）。现非 200 立即透传状态码并标记
  BYPASS。**行为变更**：经缓存中间件的错误响应状态码恢复正常。
- **X-Rise-Cache 只有 HIT 态（P2）**：包文档承诺 HIT/MISS/BYPASS
  三态，实际未命中无标记。现未命中 MISS、命中覆盖 HIT、放弃缓存
  （非 200 / 超限 / handler 出错）标记 BYPASS。
- **pprof 前缀匹配过宽（P2）**：`/debug/pprof-evil` 等无关路径命中
  前缀后被 pprof mux 以 404 短路，路由自己的 404/处理逻辑被遮蔽。
  现按路径边界精确匹配。
- **binding 缺 uint 系分支（P2）**：cache 解码出的 uint64 等来源
  绑定到结构体字段报 "cannot convert"。现 toInt/toBool/toFloat 补齐
  uint/8/16/32/64 分支（与 codec K-2 修复同类对齐）。
- **upload.StampName 同秒覆盖（P2）**：同一秒内两个同扩展名上传
  生成完全相同的文件名，Save 对显式名默认覆盖——静默丢文件。现
  文件名加 4 字节 crypto/rand 随机段。
- **DoUpdateWhere 操作符裸拼（P1）**：ON CONFLICT DO UPDATE WHERE
  的 op 未走白名单、任意字符串直拼进 SQL（实测含 `; DROP TABLE` 的
  串原样渲染）。现 op 走值比较白名单，非法操作符记入 buildErr
  执行时抛出。**行为变更**：原先未校验的任意 op 现在拒绝。
- **OnConflict 冲突列重复追加（P2）**：Replace 等内部路径在已有
  声明之上再追加，生成 `ON CONFLICT (a, b, a, b)` 重复目标。现
  声明自动去重（含用户连续声明）。
- **事务内 SQL 漏观测（P2）**：pgx.Tx.Query/Exec 不携带 observer，
  慢 SQL 告警、失败记录、trace Sink 对事务内语句（长事务持锁的
  重灾区）完全不可见。现钩子随 StartTrans/Transaction/嵌套事务
  三层透传。
- **写入语句缺表名报错难懂（P3）**：Update/Delete/SetInc/InsertAll
  未设表名时生成 `UPDATE  SET` 让数据库报语法错。现统一返回
  明确的 `table not set` 错误。
- **聚合与写入方法绕过 prepareQuery（P1）**：orm 的
  Sum/Min/Max/Avg/Column/SetInc/SetDec/InsertMap/InsertAllMap 直接走
  内部查询对象，范围方法拼错名时错误静默、条件全丢——实测
  `Scope("typo").SetInc("age")` 会生成无 WHERE 的全表 UPDATE。
  现聚合方法走 prepareQuery（含全局范围），写入方法执行前检查
  范围错误（行为变更：拼错范围名不再静默）。
- **paginate 分页条 href 注入（P2）**：HTML() 把请求 Path 未转义
  拼进 href，Path 含引号（如 %22 解码后）会截断属性注入事件处理器。
  现 href 经 html 转义。
- **cast:"bool" 配置错误 panic（P2）**：bool cast 标在非 bool 字段上，
  解码/编码双向直接 panic（reflect: SetBool on string Value）打穿请求。
  现双向校验字段类型返回明确错误；顺带修复 array cast 对非 string
  元素切片的 SetString panic。

### T8 校验审查修复

- **[]any 形式的规则被静默吞掉（P2）**：`[]any{"require","max:25"}`
  （JSON 配置加载的常见类型）此前整个字段的校验失效且无任何提示，
  空值也能通过 require。现支持 []any（元素须为字符串），完全不支持的
  类型与 nil 规则显式报错——「校验被悄悄跳过」比直接报错危险。
- **validate 缺 uint 系分支 + boolean 语义破坏（P2）**：toFloat/
  integer/float 规则对 uint 系来源（cache 解码产物）判负；boolean
  规则对任意整数放行（42 也算布尔）。现补 uint 系，boolean 收紧为
  TP 语义（0/1/true/false）（行为变更）。
- **场景名拼错静默回落全字段（P3）**：Check(data, "creat") 场景未
  注册时静默校验全部字段，本不该参与的字段混进来。现显式报错
  （行为变更）。

### T9 工具链审查修复

- **skeleton 的 .DS_Store 进 embed（P3）**：`all:skeleton` 把
  macOS Finder 垃圾文件打进二进制，`rise new` 会写入每个新项目。
  现删除该文件，并在 Create 里兜底过滤 .DS_Store/Thumbs.db/
  desktop.ini（防 Finder 再生成后复发）。
- **ToMap 丢弃已预载关联（P2）**：With("posts") 预载后 ToMap 输出
  不含 posts，与 TP 的 toArray 语义不一致。现输出已预载关联（键为
  关联名），子模型递归 ToMap，受 hidden/visible 约束。
- **volist 变量 offset/length 渲染必炸（P3）**：thinktpl 的
  offset/length 传变量时生成裸 get 表达式，get 被当成零参函数，
  编译通过但渲染必然失败且报错难懂。现变量表达式经参数级括号包装。
- **volist 的 empty 不支持变量（P3）**：empty="$msg" 原样输出字面
  文本。TP 支持 empty 传变量，现以 $ 开头时编译成取值指令，
  字面量路径行为不变。

## [0.4.0] - 2026-12-08

### Breaking Changes

- **签名 Cookie 的 MAC 输入加入 Cookie 名**：此前签名的 payload 是 `value|ts`，
  不含 Cookie 名——同一 Jar 下低敏 Cookie 的签名值可移植到高敏 Cookie 名上
  仍然验签通过（签名移植）。现 payload 为 `name|value|ts`，**已签发的旧
  Cookie 全部验签失败**；影响温和：用户重新访问时服务端会重签重发。
  迁移：依赖旧签名 Cookie 持久登录的业务，升级后会话需重新建立。
- **内存缓存驱动多次 Get 返回同一引用**：解码结果现驻留在条目里（首次
  Get 解码，之后直接返回缓存值，不再每次 JSON 解码）——热缓存 CPU 开销
  显著下降，但 file/redis 驱动每次都是新鲜解码。调用方应把取回的值当
  只读，对返回 map/slice 的原地修改会被下一次 Get 看见（此前每次 Get
  都是独立副本）。标量类型无差异。

- **`WithDebug` 从"空承诺"变成真覆盖**：此前 `Boot` 用 `cfg.Bool("app.debug", o.debug)`
  读取，配置里存在 `app.debug` 键时选项被静默忽略，与文档"覆盖配置"相反。
  现用 `debugSet` 标记区分「未调用 WithDebug」与「显式设成 false」，调用过即以
  选项为准。迁移：若曾有 `config/app.yaml` 写 `debug: true` 同时传
  `WithDebug(false)` 的用法（旧行为实际仍开启调试），现按预期关闭；要保留开启
  请显式传 `WithDebug(true)`。
- **`WhereColumn` 的操作符收口白名单**：op 此前原样拼进 SQL（`QuoteIdent(a) + " " + op + ...`），
  现只接受白名单内的操作符——基础比较符（`=`/`<>`/`>`/`>=`/`<`/`<=` 及 eq/gt 等别名）、
  LIKE 族（另一列作模式）、PG 定点收录（`@>`/`<@`/`&&`/`~` 族/`@@`/`%`/`OVERLAPS`/
  `IS [NOT] DISTINCT FROM`/`SIMILAR TO`）与 MySQL 的 `<=>`（完整清单见
  `db` 包 `columnOpAlias`）；其余 op 记入 `buildErr`、执行时抛出
  （此前能用的自定义操作符如 `~~` 会开始报错）。迁移：确需非白名单操作符请显式改用
  新增的 `WhereColumnRaw`（可信输入逃生口）。
- **`DoUpdateWhere` 的操作符收口白名单（与 WhereColumn 同款）**：upsert 的
  `WHERE` 条件操作符此前同样原样拼进 SQL。现走 `normalizeOp` 白名单（单值
  比较符），非法 op 记入 `buildErr` 执行时抛出；此前能用的 `IN`/`BETWEEN`/
  `NULL`/`NOTNULL` 与该签名语义不符，本就不该配单值参数。
- **orm 范围名拼错不再静默**：`Scope("typo")` 后调用 Sum/Min/Max/Avg/Column/
  SetInc/SetDec 等方法，此前静默丢掉范围（`SetInc` 甚至生成无 WHERE 的全表
  UPDATE）；现聚合与写入路径对范围错误统一报错。迁移：修正拼错的范围名即可，
  无正当依赖旧静默行为的场景。
- **validate 的 boolean 规则收紧**：此前任意 int/int64 都通过 boolean 规则
  （42 也算布尔）；现对齐 TP 语义只接受 true/false/0/1（'0'/'1'）。
- **validate 的未注册场景显式报错**：`Check(data, "creat")` 场景名拼错时，
  此前静默回落为全字段校验；现返回「场景未注册」错误。迁移：修正场景名。
- **405 对浏览器返回 HTML 错误页**：此前 405 恒为 JSON；现在 Accept 含
  text/html 的请求拿到 HTML 错误页（API/AJAX 不受影响）。迁移：若有
  前端逻辑依赖「405 响应体是 JSON」，改用 `X-Requested-With: XMLHttpRequest`
  或 `Accept: application/json`。
- **URL() 对斜杠形式生成模块地址**：此前 `app.URL("user/read")` 对未注册
  的斜杠形式返回空串；现按 TP 语义生成模块地址（生成侧宽松）。迁移：
  若有调用方依赖斜杠形式返回空串做降级判断，改用点分路由名
  （点分名未注册仍返回空串）。
- **泛二级 `*` 的 pan 值与 www 判定对齐 TP**：4 段 host（如
  `a.b.example.com`）此前 pan 取最左段 `a`，现按 TP 的
  `Route::checkDomain` 取 subDomain 末段 `b`（host 去掉末两段后的最后
  一段，根域按 2 段假设）；倒数第二段为 www 的 host（`a.www.example.com`）
  此前误命中泛二级，现与裸域一致整体跳过。3 段 host 行为不变。
- **Bind 自动命名撞名 fail-fast**：不同路径的自动命名冲突此前静默跳过
  （名字保留先注册者），现装配期 panic——静默会让 `app.URL("blog.read")`
  悄悄反查到错误地址且无提示，与 Name() 重名 panic（Y8）、Resource
  的 fail-fast 立场对齐。同路径的动词配对（GetUserInfo + PostUserInfo
  共用 `blog.user_info`）仍合法放行。

### 新增

- **URL 反查支持 TP 模块寻址（迁移兼容）**：`app.URL("user/read")` /
  `URL("index/user/read")` / `URL("user")` 此前对斜杠形式一律返回空串，
  现按 TP 的 `Url::parseUrl` 语义生成模块地址——生成侧宽松，不校验
  目标是否已注册，无效地址请求期 404。带参数时按 TP 默认 pathinfo
  风格补默认模块前缀（`/index/user/read/id/7`，参数经多模块解析注入）；
  值含 `/` 的参数改走查询串；不追加伪静态后缀。点分路由名优先级不变。
  详见 migration-guide §2.2。
- **405 响应内容协商**：浏览器（Accept: text/html）此前拿到 JSON 的
  method not allowed，现返回 HTML 错误页（对齐 TP 的错误页行为），
  页面含路径、方法与 Allow 清单；API/AJAX 客户端（无 text/html 偏好、
  `application/json`、`X-Requested-With: XMLHttpRequest`）仍拿 JSON，
  默认行为不变。OPTIONS 的 204+Allow 语义不变；route:gen 生成的 Any
  路由让 OPTIONS 落到业务 action 维持现状（自动拦截会破坏 CORS 预检）。

- **HTTP Server 超时可配置**：`Run` 此前只设 `ReadHeaderTimeout`，慢速读
  body、挂死连接与空闲连接不受保护（slowloris 变体攻击面）。现默认开启
  `ReadTimeout=30s` / `WriteTimeout=60s` / `IdleTimeout=120s` /
  `MaxHeaderBytes`，可经 `app.server_read_timeout` / `app.server_write_timeout`
  / `app.server_idle_timeout` / `app.server_max_header_bytes` 覆盖。
- **`Session.Regenerate()` 会话 ID 轮换**：登录成功、提权、改密码后调用，
  数据保留、换新 ID；旧记录在 Commit 时销毁，客户端收到新 Cookie——
  会话固定的标准防线（此前框架无任何 ID 轮换能力）。
- **会话存储防 DoS**：csrf 中间件对无 Cookie 请求惰性建会话 + 每请求
  commit，匿名请求可在 TTL 窗口内打爆存储。内存驱动新增条目上限
  （默认 100k，`session.max_entries` 可调），满载先清过期、再按过期时间
  驱逐；文件驱动新增后台 janitor（每分钟清扫过期 .sess 文件，与内存
  驱动行为对齐）。
- **签名 Cookie 时效校验 `cookie.Options.MaxAge`**：>0 时 verify 校验签名
  内时间戳，超龄判负，防「签名泄露后永久重放」；默认 0 不校验（向后兼容）。
- **上传内容嗅探 `upload.AllowMime`**：读文件头 512 字节用
  `http.DetectContentType` 校验真实类型，与扩展名白名单互补——防改后缀
  把 HTML/脚本伪装成图片上传（静态托管下即存储型 XSS）。

- **基准回归门禁 `scripts/bench-check.sh`**（架构评审 AR7）：热路径基准
  （调度/路由匹配/ServeHTTP）`-count=5` 取最小 ns/op，对照
  `scripts/bench-baseline.txt` 机器绑定基线做数量级比对（阈值默认 2×，
  `BENCH_THRESHOLD` 可调）；CI 不做比对（共享 runner 噪声不可信），
  门禁挂在发版流程——打 tag 前本机必跑，换机/升级后 `--update` 重新生成基线。
- **兼容性策略文档**（`docs/compatibility-policy.md`）：定义公开 API 面、
  0.x 期 breaking 规则（Unreleased 强制 Breaking Changes 节）、弃用流程
  （`Deprecated: ` 规范标记保留到 1.0）、1.0 后 apidiff 门禁计划。
- **依赖方向门禁 `tools/depcheck`**：兑现规划 §7.1「依赖规则 CI 强制检查」
  ——根包 fan-in 白名单（exception/trace/console/risetest/http 扩展中间件
  及应用层产物）+ db 底层纯净检查；已挂入 CI lint 与 `scripts/check.sh`。
  新包依赖根包必须先改白名单并写明理由。
- **doccheck 弃用标记检查**：导出符号注释提到弃用（deprecated）却没用
  「Deprecated: 」规范标记时 CI 失败——godoc 渲染与 IDE 提示只认这个前缀。
- **脚手架配置可见性补齐**：`rise new` 生成的项目新增 `config/lang.yaml`
  与 `lang/zh-cn.yaml` 多语言骨架（此前 lang 能力完全隐形）；
  `config/database.yaml` 补齐 `dsn`/`schema`/连接池四项的注释说明；
  README 目录树与配置节同步更新。
- **新增 `docs/configuration.md` 配置参考**：全部配置键的权威清单
  （键名/类型/默认值/语义），含环境变量映射规则与
  「env 只覆盖 yaml 已存在键」的 footgun 说明；
  如实标注三个预留未消费键（`empty_controller`/`url_route_must`/`url_common_param`）。
- **`database.log_sql` 联动 Trace 面板**：自动挂载的面板默认只显示表名，
  `database.log_sql: true` 时同时驱动「日志附全文」与「面板显示 SQL 原文」，
  一个键管一个语义。指南（01/04 章）补 Trace 面板与签名 Cookie 用法，
  并修正 4.7 节过时的「CSRF 未内置」表述。
- **Trace 面板升格为框架约定**：`config/app.yaml` 写 `trace: true`（且 debug 模式）
  时 `Boot` 自动挂载面板，业务代码不再手工 `app.Use(trace.Middleware(...))`。
  应用需 blank import 启用能力：`import _ "github.com/baibanser/risego-framework/trace"`；
  开了配置但未导入、或非 debug 模式开启时，启动日志给出相应告警。
  脚手架（`rise new`）与全部示例已改为配置驱动。
- **签名 Cookie 接线**（此前 `http/cookie` 包无任何调用方）：
  新增 `c.Cookie(name)`（验签读取）/ `c.SetCookie(name, v)` / `c.DeleteCookie(name)` /
  `c.CookieJar()`，对应 TP 的 `cookie()` 门面。密钥走 `app.key` 配置，
  环境变量 `APP_KEY` 兜底（显式读取，不依赖 yaml 里是否预留键位）；
  密钥不足 32 字节启动直接失败，未配置时告警并降级为不签名；
  `cookie.path/domain/secure/samesite` 可配。`.env.example` 已加入 `APP_KEY`。
- **SQL 观测到 Trace 面板的全链路打通**：`db/instrument` 新增 ctx 携带的
  `Sink` 接口，驱动观测钩子全量转发 SQL 到面板收集器；观测钩子改为始终
  安装（阈值只门控慢日志）；`orm.Base` 携带查询 ctx——Save/Delete 写路径
  的 SQL 同样进面板；查询必须带请求 ctx（`WithContext`）才会出现在面板里。
- **`db.OrderSafe`**：只接受 `[A-Za-z_][A-Za-z0-9_]*`（可带一个 `.` 前缀）的
  字段名与 asc/desc 方向的安全排序入口；校验失败走 `buildErr`、执行时抛出，
  不静默忽略。用于把请求参数映射成排序，配合 `db` 包新增的「标识符与值」红线文档。
- **`upload.NoOverwrite()`**：`Save` 指定文件名时可要求 `O_EXCL` 语义——
  目标已存在即返回错误，不再静默覆盖。
- **`db.WhereColumnRaw`**：`WhereColumn` 的可信输入逃生口，op 不做白名单校验、
  原样拼进 SQL，服务 extensions 操作符（`~~` 等）这类无法枚举的场景；
  `Cond.WhereColumnRaw` 同步提供。

### 变更

- **响应收尾钩子正式化为 `c.OnResponseFlush`（ADR-NEW-2，v0.4 开批）**：
  中间件收尾钩子此前经 request context 透传（`WithResponseFlusher` 每次注册
  都 `context.WithValue` 复制请求链），现改为直接挂 `*Context`——池化复用、
  `reset` 自动清空、零额外分配。语义不变：FIFO 注册序（内层先注册先收尾，
  回放缓冲给外层）、最终错误透传、请求 goroutine 同步执行。新增
  `OnResponseFlushFunc` 函数便捷形态。**`WithResponseFlusher` 标记
  Deprecated**（保留为转发壳，v1.0 移除）——存量代码零改动仍可运行，
  迁移即把 `rise.WithResponseFlusher(c, f)` 改为 `c.OnResponseFlush(f)`。

- **`rise.Download` 流式化，不再整块读进内存**：此前 `os.ReadFile` 把整个文件
  读进 `Body`——大文件（CSV 导出、视频）每个请求占满一份内存，且不支持
  `Range`。现改为惰性打开（构造期只 `os.Open`+`Stat`，文件不存在/是目录仍
  立即返回 404，与旧行为一致），写出经 `io.Copy` 逐块传输；请求链路里可
  Seek 的内容自动升级为 `http.ServeContent`——免费获得 Range 断点续传、
  `Last-Modified` 条件请求与 206/416 状态语义。`Response` 新增 `Content`
  `io.Reader` 与 `ModTime` 字段承载流式语义（`Body` 与 `Content` 互斥）；
  写出方在写完（含出错路径）后关闭实现了 `io.Closer` 的 Content，调用方
  无需手动管理文件句柄。
- **`Negotiate` 的流式出口**：控制器可直接 `return someReader`——逐块透传
  不落内存。与上一条共用 `Response.Content` 通道。

- **生产环境调试守卫改为「显式 opt-in 才放行」**：`app.env=production` 下配置写
  `debug: true` 仍拒绝启动，但 `rise.WithDebug(true)` 现在可放行（启动 Warn 留痕），
  用于生产临时排查——此前所有生产调试一律被拦，该选项在生产等于失效。
  `docs/configuration.md`、`docs/migration-guide.md`、`docs/guide/01-start.md`、
  `docs/guide/04-auth.md` 的相关表述同步更新。
- **ADR-3：route 不拆独立包**：规划中「M2 再拆」的悬置承诺正式关闭——
  `rise.Router` 依赖 `rise.Context`，拆包产生循环依赖；根包即路由 DSL
  （`dispatch.go`/`group.go`/`bind.go`/`url.go`）。规划文档 §7.1/§7.2 同步更新。
- **方言边界澄清（ADR-1）**：明确运行时执行层（`App.DB`、事务、连接池、集成测试）
  仅支持 PostgreSQL；`db/grammar/mysql` 定位为 SQL 生成层的实验性第二实现，
  不能通过配置切换，API 与行为可能无通知变更。同步更新 `db/grammar.go` 的
  Grammar 注释、`App.DB()` 注释、mysql 包文档、README 与迁移指南。
- **标识符通道红线成文**：`db` 包文档新增「标识符与值」一节，明确表名/字段名/
  排序/分组属于可信输入，给出白名单映射示例；`Table`/`Field`/`Join`/`Order`/
  `Group` 的注释同步标注。
- **注册期 API 契约成文**：根包文档新增「并发模型」，写明 `Use`、路由注册、
  `Miss`、`Alias`、`SetDebug`、`SetConfig`、`RegisterTraceFactory` 只能在
  Serve 开始前调用（运行期调用是 data race），并说明 `*Context` 不可跨
  goroutine 传递。
- **`rand.Read` 忽略返回补注释**：`session.newID` 与 `upload.randomName` 注明
  crypto/rand.Read 自 Go 1.24 起不返回错误（失败即 panic），避免后人误判为漏处理。

### 修复

- **`Negotiate` 缺 `io.Reader` / `*template.HTML` 分支（文档承诺与实现不符）**：
  `doc.go` 明确写着「`io.Reader` → 流式透传」「`*template.HTML` → HTML 原样
  输出」，但类型分支没有这两个 case——返回 `io.Reader` 会被 `json.Marshal`
  成 `{}` 静默输出，返回 `*template.HTML` 同样落进 JSON 分支。两个分支已补齐
  （io.Reader 走新增的流式通道）。

- **框架级 panic 兜底**：handler/中间件 panic 此前穿透到 net/http——客户端
  拿到连接重置、会话不落盘、错误渲染器接不到。现 `serve` 内 recover：
  记日志（含栈）、提交会话、未开写时渲染统一 500 页；`panic(Abort(...))`
  映射出对应状态码。响应已开写时只记日志，避免 superfluous WriteHeader。
- **会话与缓存文件权限收紧**：会话文件 0644→0600、目录 0755→0700（缓存
  文件驱动同此）。会话内容含登录态，同机其他用户此前可读。
- **`paginate.Links` 去掉 O(lastPage) 遍历**：候选页排序合并代替从 1 循环
  到最后一页——total 千万条、size=1 时此前是一次百万次循环。

依据 `docs/risego-review-v1.0.md` 审查报告（全部 5 个 Blocker 与 13 项建议核实为真）：

- **🔴 B1 占位符冲突**：EXISTS 子查询、UNION 各臂此前各自从 `$1` 重新计数，
  外层带参数时占位符冲突、参数错绑（真实 PG 报 `expected 1 arguments, got 2`）。
  重构为 `buildSelectAt(start)` 全树续接计数；`WhereRaw` 的 `$N` 亦按外层
  位置重编号。真实 PG 执行测试兜底。
- **🔴 B2 XOR 非法 SQL**：PG 没有语句级 XOR 关键字（`syntax error at or near "XOR"`），
  渲染层按左结合展开为布尔等价式 `(a AND NOT b) OR (NOT a AND b)`，
  NULL 语义与 MySQL 一致。
- **🔴 B3/P10 条件静默丢失**：`WhereGroup` 内解析错误、`WhereExists` 回调返回 nil、
  `WhereTime` 规则拼错此前全部静默丢弃——统一走 `buildErr` 执行时抛出
  （丢一条条件可能等于丢掉整个租户隔离）。
- **🔴 B4 WithTrashed 丢条件**：此前整棵重建查询，链上业务条件（租户过滤等）
  全部丢失，构成越权读。改为按软删除标记精确移除/反转该条条件。
- **🔴 B5 WithCount 双口径**：BelongsTo 悬空外键不再硬编码返回 1（回库验证存在性）；
  计数查询增加软删除感知，与 preload 口径一致；关联 IN 键集按绑定参数上限分块。
- **P6 session.Memory 数据竞争**（-race 实测复现）：Read/Write 改为副本语义，
  存储 map 不越过锁边界；过期条目 Read 命中即清 + 低频 janitor。
- **P5 cache.Memory**：Increment 保留原条目 TTL（带 TTL 的计数器自增不再变永生键）；
  新增惰性 janitor 清扫过期条目。
- **P1-P3 热路径（P2 红线）**：参数化别名注册期预编译（请求期零切分，同桶按注册
  顺序匹配）；`Bus.Len()` 替代 `Names()`（不再每请求分配+排序）；
  `Context.All()` 按请求缓存合并结果（SetRouteVars 时失效）。
- **P4/P7-P13 健壮性**：多模块回退按真实方法匹配（GET 兜底保持 TP 语义）；
  新增 `ChunkByID` keyset 翻页；`InsertAll` 按 65535 绑定参数上限自动分块；
  `Order("id desc, name asc")` 多列字符串正确拆段；`app.trusted_proxies`
  可信代理（默认只信 RemoteAddr）；`database.sslmode` 可配；JSON body 超限显式报错
  （`app.max_body_bytes`）；405/OPTIONS 经中间件链写出；时间列解析失败走错误通道
  （不再静默置零）；`InputInt` 严格解析；`Value(field)` 以指名字段为准。
- **`Context.IP()` 过滤非法 XFF 条目**：非 IP 内容此前会被当作客户端 IP 原样
  返回（反代原样透传客户端 XFF 的配置下可被注入任意字符串），污染限流键、
  封禁名单与审计日志。现在跳过非法条目继续向左，全部非法时回退直连地址。
- **`App.Close()` 聚合释放错误**：cache / sessions 的关闭错误此前被 `_ =` 吞掉，
  现与日志句柄一起用 `errors.Join` 返回（`pgx.Conn.Close` 本身无返回值）。
- **thinktpl 模板名禁止越出 root**：`loadNamed` 先 `filepath.Clean` 再校验，
  `../x`、`a/../../x` 与绝对路径一律报错，不再能读到模板根目录外的文件。
- **dispatch 跳转目标 scheme 白名单**：`Referer` 等来源只放行相对地址与
  http/https，`javascript:` / `data:` 被丢弃；页面跳转与 JSON 返回共用同一判定。
- **`RegisterTraceFactory` 改原子指针**：注册与 Boot 跨 goroutine 时不再构成
  data race（`atomic.Pointer`），并明确只允许 init 期调用。

## [0.3.0] - 2026-12-07

### 新增

- **`rise.Download()` 文件下载响应**（TP `download()`）：RFC 6266/5987 编码，
  中文文件名现代浏览器正确保存；文件缺失返回 404
- **验证器补三条规则**：`method:GET,POST`（HTTP 方法白名单）、`activeUrl`
  （域名可解析出 IP，先语法预校验再查 DNS）、`allowIp`/`denyIp`
  （CIDR 网段 + 单 IP；非法 IP 两边都不过）
- **ORM 全局查询范围**（TP `$globalScope`）：模型声明 `GlobalScopes() []string`
  复用 `ScopeXxx` 方法，所有查询自动应用（多租户过滤、状态过滤的典型场景）；
  `WithoutGlobalScopes()` 单次跳过。范围拼错名在执行时报错；Paginate 内部
  不会重复应用
- **请求缓存中间件** `http/reqcache`（TP `request_cache`）：
  `app.Use(reqcache.Middleware(app.Cache(), ttl))`，GET/HEAD 的 200 响应在
  TTL 内直接回放（缓存键含查询参数）；`X-Rise-Cache` 头标记命中；
  超过 1MB 或非 200 放弃缓存；错误页永不缓存；与 trace 面板共存时
  缓存存的是面板追加之前的干净内容
- **缓存标签**（TP `Cache::tag`）：`cache.Tag(store, "user_1").Set/Clear/Remember`，
  按标签聚合失效；装饰器实现，memory/file/redis 三驱动通用，同一键可挂多标签
- **模板 `url` 标签**（TP `{url: ...}`）：`{url name="post.read" id="$post.id" tab="info"}`
  按命名路由生成地址，变量/字面量参数混合，未用参数自动拼查询串；
  Boot 时自动绑定 `app.URL`，独立使用 thinktpl 可 `SetURLBuilder` 注入；
  缺 name / 变量路由名在编译期报错，未知路由渲染为空链接
- **`WhereXor` 查询条件**（TP `whereXor`）：`db.Query` / `db.Cond` / ORM 模型
  三层同形，`Where("a",1).WhereXor("b",2)` 生成 `a = $1 XOR b = $2`
- **pprof 诊断端点** `http/pprof`：`Middleware(Options{Enabled})` 挂载
  `/debug/pprof/*`（CPU/heap/goroutine/trace 等），默认关闭；
  处理器来自标准库 net/http/pprof，命中后走官方短路通道
- **控制器绑定** `app.Bind("/blog", &Blog{})`（TP bind + 控制器动作）：
  动作方法批量注册到前缀——`GetXxx`=GET、`PostXxx`=POST、裸动作=任意动词；
  动作名转 snake_case 路径段（`UserInfo` → `/blog/user_info`）；
  自动命名 `blog.read` 可直接 `app.URL` 反查；签名不符启动期 panic
- **流式游标** `Cursor()`（TP `cursor()`）：`db.Query.Cursor()` 与
  `orm.Model.Cursor()` 返回 `iter.Seq2` 逐行迭代，大结果集不整载内存；
  提前 break 安全关闭结果集；模型层自动应用全局范围，不做关联预加载
- **路由别名** `app.Alias(alias, target)`：别名上的一切请求按目标匹配，
  支持参数段（`/articles/:id` → `/posts/:id`，捕获值代入）与链式别名；
  对默认路由与域名路由都生效；成环启动期 panic
- **Replace 插入**（TP `insert($data, true)`）：MySQL 原生 REPLACE INTO；
  PG 翻译为 `ON CONFLICT (pk) DO UPDATE SET col=EXCLUDED.col`（未提供的
  列保留旧值——与 MySQL 整行删除重插的语义差异写进了文档）；冲突列
  取 OnConflict 声明或 pk 参数，都没有时退化为普通 INSERT
- **CSRF 表单令牌**（TP `token`/`checkToken`）：`http/csrf` 包三件套——
  `csrf.Middleware()` 全站防护（非幂等请求统一校验，失败 403 短路，
  支持 `X-CSRF-Token` 请求头供 Ajax/JSON）；验证器 `token` 规则
  （`c.Validate` 检测到 `__token__` 字段自动注入会话基准值）；模板
  `{token}` 标签输出隐藏域（`c.View` 自动注入令牌）。令牌在会话内
  稳定（Django 式），刻意不同于 TP 5.1 的每次重建——后者会让多标签页
  互相踢令牌；身份变化点（登录、改密码）显式调 `csrf.Refresh` 轮换。
  原语（crypto/rand 生成 + 常量时间比较）在 `internal/token` 共用
- **自定义标签库** `thinktpl.TagLib`（TP 标签库扩展机制）：实现
  `Name/Tags` 接口并经 `thinktpl.WithTagLib` 或 App 启动选项
  `WithTemplateTagLibs` 注册，项目即可用自定义标签封装常用 HTML 结构。
  自闭合标签（`{badge text="$status" /}`）处理函数经 `Runner.VarExpr`
  按当前作用域编译变量表达式；闭合标签（`{panel title="x"}...{/panel}`）
  经 `Runner.CompileBody` 编译内部源码，`binds` 参数可声明循环变量
  （如 `{"u": "$u"}`，内部 `{$u.name}` 按循环变量解析）。属性白名单
  超出即编译报错；与内置标签重名、跨库重名、缺 Handler 在编译入口
  一次性报出；输出仍走 html/template 转义，不绕过安全模型

### 修复

- docapi 门禁误报修正：`GlobalScopes` 是模型作者的约定方法（与 `TableName`
  同类），移出「框架必须存在」的检查清单；矩阵中 `HIT` 是响应头取值不是
  Go 符号，改写措辞绕开符号提取
- `WithResponseFlusher` 多中间件并存时互相覆盖（此前 trace 是唯一使用者
  未暴露）：改为 FIFO 列表，内层中间件先收尾回放缓冲，外层（trace 面板）
  拿到完整内容后追加注入

## [0.2.1] - 2026-12-06

### 修复

- **container：并发首次解析可能执行两次工厂**。`ResolveContext` 的单飞存在极窄
  竞态：完成者释放时先清 `s.ready` 再 `close(done)`，另一个早已查过缓存
  （未命中）的 goroutine 此刻拿到锁，看到 `ready == nil` 会把「刚完成」误判成
  「没人做过」，再执行一次工厂。窗口只有几条指令，常规压测难复现——CI race
  模式下被并发解析测试抓到。修复后解析进入循环：`ready == nil` 时在锁内重查
  instances，等待者唤醒后同样重查，工厂全局只执行一次的承诺重新成立。

### CI

- race 测试步骤失败时留下完整日志（此前失败只有一句 exit code 1，无法定位；
  本次 container 竞态正是靠它定位的）
- 新增 docapi 门禁：覆盖矩阵标 ✅ 的 API 必须真实存在于源码

## [0.2.0] - 2026-12-06

### 新增

#### 数据层

- **查询构造器补齐 ThinkPHP 完整能力**：`Join/LeftJoin/RightJoin/FullJoin`、`Alias`、
  多表 `Field`、`Distinct/Lock/Page/Union/UnionAll/When`、
  `WhereLike/WhereNotLike/WhereILike/WhereNotIn/WhereNotBetween/WhereExists/WhereNotExists`、
  `Group/Having/HavingRaw`、`Sum/Min/Max/Avg`、`Column/Chunk/SetInc/SetDec/InsertAll`。
  ORM 层同步暴露，`Model[T]` 上可直接链式调用
- **`orm.Collection[T]`**：数据集类型，支持 `Filter`/`Reject`/`Each`/`Chunk`/`Sort`/
  `First`/`Last`/`ToMap`，以及包级 `Map`/`Pluck`/`PluckMap`/`Sum`/`GroupBy`。
  `Model[T].Get()` 返回 Collection，`Select()` 仍返回 `[]*T`

#### URL 约定

- **伪静态后缀**（`url_html_suffix`）：`/index/user/read.html` 与不带后缀等价。
  三态语义与 TP 一致：`"html"` 只认该后缀（支持 `html|shtml`）、
  `""` 接受任意后缀、`false` 禁止伪静态
- **多模块自动解析**：`/index/user/read/id/1.html` 自动分发到注册的
  `/index/user/read`，参数注入为路由变量（`c.Param("id")` 与 `c.Input("id")` 都能取到）。
  支持 `app_multi_module` / `default_module` / `default_controller` /
  `default_action` / `deny_module_list` / `url_convert`
- **TP 的 URL 别名约定**：`/`、`/index`、`/index/index`、`/index/index/index`
  全部指向首页；`/user` 与 `/user/index` 都指向 `User::Index`
- **`c.Module()` / `c.Controller()` / `c.Action()`**：取当前解析出的三段
- `deny_module_list` 在路由匹配**之前**生效——即便显式注册了
  `/common/xxx` 也无法从 URL 访问（TP 里 common 本就不参与路由）

#### 模板

- **`{in}` / `{notin}`**：`value="1,2,3"` 字面量列表，或 `value="$变量"` 切片
- **`{between}` / `{notbetween}`**：闭区间（含端点）。`value` 必须恰好两个值，
  多一段少一段都报错——「写错了但能跑」比直接报错更耗调试时间。
  非数值判定为 false 而不是猜一个结果
- **`{present}` / `{notpresent}`**：有值且非空字符串
- **`{defined}` / `{notdefined}`**：仅判断「有没有」，0 / 空串 / 空切片都算有
- **`{heq}` / `{nheq}`**：严格相等，`1` 与 `"1"` 不相等（`eq` 认为相等）
- 这几个标签共用一条属性解析规则：`$` 开头当变量、数字/布尔当字面量、
  裸词当字符串。裸词当字符串这条是必需的——`value="male"` 交给 Go
  会被当成未定义函数，直接编译失败

#### 可观测性

- **Trace 面板**（`trace` 包）：开发期在 HTML 页面底部注入浮层，
  显示总耗时、SQL 条数与累计耗时、**SQL 占比**（≥50% 标红）、状态码、
  以及按耗时降序排列的 SQL 列表。`Enabled` 只在 debug 打开——
  面板会暴露 SQL 原文与参数
- 新增框架钩子 **`WithResponseFlusher`**：响应写出后给中间件一次
  「看到完整响应再改写」的机会。用 `defer` 统一收尾，
  避免在 `serve` 的多条提前 return 路径上逐个补调用
- **修掉一个真实缺陷**：`serve()` 之前用形参 `w` 而不是 `c.Writer` 写响应，
  导致中间件替换 `c.Writer`（缓冲、压缩、改写）完全无效——
  「中间件装了但没效果」很难从现象反推

- **慢 SQL 告警**：`db/instrument` 包 + `database.slow_threshold`（默认 200ms）。
  超阈值记 WARN（表名、耗时、参数个数），失败 SQL 必记 ERROR。
  `context` 里用 `instrument.WithTraceID` / `WithPath` 放标识，
  日志会自动带上，便于把慢 SQL 关联回具体请求
- **默认不记录 SQL 正文**：SQL 常带手机号、身份证等用户数据，
  整条打出去等于把隐私写进日志。排查时用 `database.log_sql: true` 临时打开，
  超长 SQL 会自动截断
- 观测钩子挂在驱动内部（`pgx.Conn.SetObserver`）而不是包一层 `Conn`——
  `App.DB()` 返回 `*pgx.Conn`，包一层接口会丢掉 `StartTrans` 等驱动特有方法
- 钩子内部 panic 被隔离：观测代码写错不应让业务查询失败

#### 写入

- **`OnConflict` / `DoUpdate` / `DoNothing` / `DoUpdateWhere`**：原子 upsert。
  统计类写入的经典问题是「先查再插/更新」在并发下丢数据——两个请求同时
  判定「不存在」，一个插入失败或互相覆盖；upsert 把判断与写入合成一条语句
- **`db.Raw`**：用于 `ON CONFLICT` 里无法用占位符表达的位置
  （`counter.hits + 1`、`excluded.updated_at`）。内容原样拼入 SQL，
  只能传代码里的常量
- `Insert` 在 `DO NOTHING` 命中冲突时返回 0 而不是 `ErrRecordNotFound`
  ——「已存在、没插入」不是错误
- `ToInsertSQL` / `ToInsertAllSQL`：调试时查看生成的 INSERT 语句

#### 查询范围

- **`Scope` / `ScopeArgs`**：命名查询范围（对应 TP 的 `scope`）。
  模型上定义 `ScopeXxx(q *Model[T]) *Model[T]`，用 `.Scope("published,recent")`
  应用；带参数用 `.ScopeArgs("byAuthor", 7)`。范围名拼错在 `Select/Count/Find/Paginate`
  上都会报错，不会静默返回全部数据
- **`Search`**：数据驱动的搜索器（对应 TP 的 `withSearch`）。
  模型上定义 `SearchXxx(q, value, all) *Model[T]`，`.Search(c.Query())` 一键套用；
  没有对应搜索器的键静默跳过（`page`/`sort` 这类参数很常见）
- 参数做类型校验：数值类型允许转换（`int` → `int64`），
  不匹配时报错并指明是第几个参数——静默零值会把「传错参数」
  变成「条件永远不成立」，排查成本很高

#### 关联统计

- **`WithSum` / `WithMax` / `WithMin` / `WithAvg`**：按关联聚合字段值，
  结果写入 `{关联}_{函数}_{字段}`（如 `orders_sum_amount`），
  `ToMap()` 自动输出，可用 `RelationSum/RelationMax/RelationMin/RelationAvg` 读取
- 四种「一对多」形态都支持：`HasMany` 直接分组；`BelongsToMany` 与
  `HasManyThrough` 会 join 中间表（少 join 一次会让结果偏大且难以察觉）；
  `MorphMany` 带 type 过滤
- 聚合列名做白名单校验——列名会拼进 SQL 的函数参数里，占位符救不了它

#### 路由

- **资源路由**：`app.Resource("/blog", rise.Resource{Index:..., Read:..., Update:...})`
  一次注册七条 REST 动作；`ResourceOnly` / `ResourceExcept` 控制子集。
  为 `nil` 的动作不注册（部分开放是显式的，不是运行时 404）。
  命名规则 `资源名.动作`，`app.URL("post.read", map[string]any{"id": 1})` 可直接生成地址

- **域名路由**（`app.Domain`）：同一进程按 Host 分发到不同路由表。
  匹配优先级与 TP 一致：精确域名 → `*.example.com` 泛子域（只吃一层）
  → `*` 兜底（`www` 除外）→ 完整 Host。支持 `PanDomain()` 读取通配部分、
  `DomainSuffix()` 补全根域名、域名组中间件、`route:list` 展示

#### 请求与响应

- **`c.Success` / `c.Error` / `c.Result`**：ThinkPHP 风格的跳转响应。
  AJAX 请求返回 `{code,msg,data,url,wait}`，页面请求渲染跳转页
- **`c.Validate`**：直接用合并后的请求参数校验，自动注入数据库连接供 `unique` 使用
- **`http/cookie` 包**：HMAC-SHA256 签名 Cookie，`Value`/`Forever`/`Delete`/`Get`；
  验签用常量时间比较防时序攻击；`ParseSecret` 强制密钥 ≥32 字节
- **`upload.Validate`**：与保存解耦的校验（`Extensions`/`MIMETypes`/`MaxBytes`），
  `MIMETypes` 做**内容嗅探**——改名成 `.png` 的 webshell 会被识别并拒绝；
  新增 `HashName`（内容哈希命名，可去重）与 `StampName`

#### 验证

- **规则补齐 12 条**：`unique`（查库去重，支持排除自身）、
  `chs/chsAlpha/chsAlphaNum/chsDash`、`after/before/expire`、
  `different`、`requireIf/requireWith`、`file/fileExt/fileMime/fileSize`
- **`validate.Extend` / `ExtendMessage`**：注册自定义规则，无需改框架代码

#### 基础设施

- **`lang` 包**：YAML 语言包、点语法 key、`{name}` 与 `:name` 两种占位符、
  `Accept-Language` 协商、当前语言 → 回退语言 → key 三级降级
- **`event` 包**：`Listen/Fire`、优先级、`Once`、`name.*` 通配、`Cancel`；
  `app_begin` 已挂接请求链路（监听器出错则不执行 handler）
- **`session.Flash`**：一次性消息（`Flash`/`GetFlash`/`AllFlash`/`Reflash`/`HasFlash`），
  存在独立命名空间，不污染普通 session 数据
- **`container.BindCtx`**：能拿到解析链的工厂注册方式，支持跨层循环依赖检测

#### 工具

- **CLI 补齐**：`make:validate` / `make:middleware` / `make:command` / `clear`

### 修复

- **模板不再静默输出空**：`{$a ? b : c}`、`{$a + $b}`、`{$Think.get.id}`、
  `{$user['name']}` 这类不支持的表达式此前会编译成功但渲染为空，现在编译期明确报错
- **`volist` 的 `offset` / `length` / `empty` 属性生效**（此前被静默忽略）；
  `mod` 属性显式拒绝而非当没写；未知属性直接报错
- **`requireIf` / `requireWith` 永不生效**：空值被主流程提前跳过，导致
  这两条「专门处理空值」的规则永远不执行
- **`container` 并发首次解析会 panic**：早期用全局 `resolving` map 判断循环依赖，
  50 个 goroutine 同时解析同一服务时第 2 个就报「循环依赖」。
  现在解析链通过 context 传递，按调用栈隔离，两种情形不再混淆
- **`container` 并发下工厂可能执行两次**：`close(done)` 先于写入实例缓存，
  等待者被唤醒时读不到值，于是又执行一次工厂。改为「先写缓存再放行」
- 方言层：`COUNT(*) as cnt` 这类函数别名此前漏加引号；
  子查询里的纯数字字面量（`SELECT 1`）被误当列名引用
- **`serve()` 用形参 `w` 而非 `c.Writer` 写响应**：中间件替换 `c.Writer`
  来缓冲、压缩、改写响应会完全失效。表现是「中间件装了但一点效果都没有」，
  很难从现象反推（由实现 Trace 面板时暴露）
- **收尾钩子漏在提前 return 路径上**：`serve()` 有 5 处提前 return
  （`app_begin` 失败、handler 报错、写入失败…），
  错误路径会绕过收尾，导致缓冲内容静默丢失。改用 `defer` 统一收尾
- **`url.go` 的 `cleanJoin` 未使用**（CI lint 失败）
- **测试库并发创建**：多个包并行跑测试时同时 `CREATE DATABASE` 会互相干扰；
  现按库名缓存结果并处理 `55006`（有人正在创建）

### 已知限制

模板层——**以下几项是有意不做，不是待办**：

- `{assign}`：数据应在控制器准备。模板里赋值会让数据流难以追踪
- `{url}`：用命名路由 `app.URL("post.show", ...)`。模板里拼 URL 会让
  路由变更导致大量页面悄然失效
- `{php}`：安全隐患，ADR 明确不做

其余：

- `lang` 未做模块级语言包覆盖（TP 的 `app/<module>/lang` 分层）
- `session.Session` 是请求级对象，不支持跨 goroutine 并发写（与 TP 一致）
- `RelationSum` 等聚合返回 `float64`，适合展示与排序，**不适合记账**；
  需要精确金额请存整数分或用 `decimal`
- MySQL 方言为实验性：`OnConflict` 走 `ON DUPLICATE KEY UPDATE`，
  但没有「指定冲突列」的概念，`columns` 参数会被忽略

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

[Unreleased]: https://github.com/baibanser/risego-framework/compare/v0.3.0...HEAD
[0.3.0]: https://github.com/baibanser/risego-framework/compare/v0.2.1...v0.3.0
[0.2.1]: https://github.com/baibanser/risego-framework/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/baibanser/risego-framework/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/baibanser/risego-framework/releases/tag/v0.1.0
