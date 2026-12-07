# 能力覆盖矩阵（对照 ThinkPHP 5.1）

> 用途：**防止「按能力清单开发、而非按需求矩阵验收」的偏差**（见 `audit-v1.md` §五 根因分析）。
>
> 规则：PR 里新增/变更框架能力时，必须同步更新本表。CI 不强制（矩阵是文档不是代码），
> 但代码评审时以此为检查清单。
>
> 状态图例：`✅` 已实现并测试 · `⚠️` 部分实现 · `❌` 未实现 · `🔵` 有意降级（L2/L3，需理由）· `—` 不适用

---

## 图例：L0–L3 保留度（来自规划 §4）

| 级别 | 含义 |
|---|---|
| L0 | 完全保留：语义、形态、命名 1:1 |
| L1 | 形变保留：心智一致，载体改 |
| L2 | 弱化：能力降级，有替代方案 |
| L3 | 放弃：Go 无对应物或成本过高 |

---

## 一、数据库查询构造器（`db.Query`）

TP 的 `Query.php` 共 143 个公开方法。下表按功能分组，列「TP 方法 → RiseGo 状态」。

### 1.1 基础子句

| TP | RiseGo | 级别 | 状态 |
|---|---|---|---|
| `name($name)` | `db.Name(conn, "user")` | L0 | ✅ |
| `table($table)` | `db.Table(conn, "user")` / `.Table()` | L0 | ✅ |
| `alias($alias)` | `.Alias("u")` | L0 | ✅ |
| `field($field)` | `.Field("id", "name")` | L0 | ✅ |
| `fieldRaw` | `.Field("COUNT(*) as cnt")` | L1 | ✅ |
| `order($order)` | `.Order("id desc")` | L0 | ✅ |
| `orderRaw` | 用 `.Order("RANDOM()")` 或 Raw | L2 | ⚠️ |
| `orderRand` | `.Order("random")` | L1 | ✅ |
| `limit` / `limit($o,$l)` | `.Limit(10)` / `.Limit(10, 20)` | L0 | ✅ |
| `page($p, $rows)` | `.Page(2, 15)` | L0 | ✅ |
| `group($group)` | `.Group("role_id")` | L0 | ✅ |
| `having($having)` | `.Having("COUNT(*)", ">", 3)` / `.HavingRaw()` | L0 | ✅ |
| `distinct($distinct)` | `.Distinct()` | L0 | ✅ |
| `lock($lock)` | `.Lock()` → `FOR UPDATE` | L0 | ✅ |
| `union` / `unionAll` | `.Union(q)` / `.UnionAll(q)` | L0 | ✅ |
| `comment($comment)` | — | L3 | ❌ （SQL 注释对调试有用，Go 有日志替代） |
| `force($index)` | — | L3 | ❌ （PG 无 index hint） |
| `strict($strict)` | — | L3 | ❌ （字段严格检查靠编译期结构体） |
| `cache($cache)` | 用 `cache` 包包装 | L2 | 🔵 |
| `fetchSql(true)` | `.ToSQL()` — 返回 `(sql, args)` | L1 | ✅ |
| `buildSql` | `.ToSQL()` | L1 | ✅ |
| `getLastSql()` | 日志 / `db.Listen` | L2 | ⚠️ |
| `exp` | `.WhereRaw` | L1 | ✅ |

### 1.2 连接（JOIN）

| TP | RiseGo | 级别 | 状态 |
|---|---|---|---|
| `join($join)` | `.Join(table, on)` | L0 | ✅ |
| `leftJoin` | `.LeftJoin(table, on)` | L0 | ✅ |
| `rightJoin` | `.RightJoin(table, on)` | L0 | ✅ |
| `fullJoin` | `.FullJoin(table, on)`（PG） | L0 | ✅ |
| `join` 数组形式（多表一次传） | 链式多次调用 | L1 | ✅ |
| `join` 带 `USING` | 用 `on` 表达 | L2 | 🔵 |

### 1.3 条件（where 全家桶）

| TP | RiseGo | 级别 | 状态 |
|---|---|---|---|
| `where(field, op, val)` | `.Where("age", ">", 18)` | L0 | ✅ |
| `where(field, val)` | `.Where("id", 1)` | L0 | ✅ |
| `where(array)` | `.Where(map[string]any{...})` | L0 | ✅ |
| `where(closure)` | `.WhereGroup(func(g *db.Cond){...})` | L1 | ✅ |
| `whereOr` | `.WhereOr(...)` | L0 | ✅ |
| `whereXor` | — | L2 | ❌ （XOR 极少用，可用 WhereGroup 组合） |
| `whereIn` / `whereNotIn` | `.WhereIn()` / `.WhereNotIn()` | L0 | ✅ |
| `whereNull` / `whereNotNull` | `.WhereNull()` / `.WhereNotNull()` | L0 | ✅ |
| `whereLike` / `whereNotLike` | `.WhereLike()` / `.WhereNotLike()` | L0 | ✅ |
| `whereILike`（PG 大小写不敏感） | `.WhereILike()` | L0 | ✅ |
| `whereBetween` / `whereNotBetween` | `.WhereBetween()` / `.WhereNotBetween()` | L0 | ✅ |
| `whereColumn` | `.WhereColumn("a", "=", "b")`——op 走白名单，自定义操作符用 `WhereColumnRaw` | L0 | ✅ |
| `whereRaw` | `.WhereRaw("a = $1", 1)` | L0 | ✅ |
| `whereOrRaw` | 用 `WhereGroup` 包一层 | L1 | ⚠️ |
| `whereExists` / `whereNotExists` | `.WhereExists(fn)` / `.WhereNotExists(fn)` / `.Where("id", subQuery)` | L0 | ✅ |
| `whereExp` | `.WhereRaw` | L1 | ✅ |
| `whereTime(field, 'today')` | `.WhereTime("t", "today")` | L0 | ✅ |
| `whereBetweenTime` | — | L2 | ❌ （用 `WhereBetween` 传时间值） |
| `when($cond, fn)` | `.When(cond, func(q) *db.Query {...})` | L1 | ✅ |

### 1.4 读取

| TP | RiseGo | 级别 | 状态 |
|---|---|---|---|
| `find()` | `.Find()` → `map[string]any` | L0 | ✅ |
| `findOrFail` | 判定 nil 后返错 | L1 | ⚠️ |
| `findOrEmpty` | `.Find()` 返回 nil | L0 | ✅ |
| `select()` | `.Select()` → `[]map[string]any` | L0 | ✅ |
| `selectOrFail` | — | L2 | ⚠️ |
| `value($field)` | `.Value("name")` | L0 | ✅ |
| `column($field, $key)` | `.Column("name", "id")` | L0 | ✅ |
| `chunk($n, fn)` | `.Chunk(100, fn)` | L0 | ✅ |
| `cursor()` | — | `Query.Cursor()` / `Model.Cursor()`：流式逐行迭代（iter 迭代器），提前 break 安全关闭，不做关联预加载 | ✅ |
| `aggregate` | 见聚合组 | L0 | ✅ |

### 1.5 聚合

| TP | RiseGo | 级别 | 状态 |
|---|---|---|---|
| `count()` | `.Count()` | L0 | ✅ |
| `sum($f)` | `.Sum("amount")` | L0 | ✅ |
| `min($f)` | `.Min("age")` | L0 | ✅ |
| `max($f)` | `.Max("age")` | L0 | ✅ |
| `avg($f)` | `.Avg("score")` | L0 | ✅ |

### 1.6 写入

| TP | RiseGo | 级别 | 状态 |
|---|---|---|---|
| `insert($data)` | `.Insert(data)` | L0 | ✅ |
| `insertGetId` | `.InsertGetID(data, "id")` → `RETURNING` | L0 | ✅ |
| `insertAll($dataList)` | `.InsertAll([]map[string]any{...})` | L0 | ✅ |
| `insert($data, true)`（replace） | `.Replace(data, pk)`：MySQL 原生 REPLACE INTO；PG 翻译为 ON CONFLICT DO UPDATE SET col=EXCLUDED.col（未提供列保留旧值，与 MySQL 差异见注释） | L1 | ✅ |
| `update($data)` | `.Update(data)` | L0 | ✅ |
| `delete()` | `.Delete()` | L0 | ✅ |
| `setField($f, $v)` | `.Update(map...)` | L1 | ✅ |
| `setInc($f, $n)` | `.SetInc("stock", 1)` | L0 | ✅ |
| `setDec($f, $n)` | `.SetDec("stock", 1)` | L0 | ✅ |

### 1.7 事务与原生

| TP | RiseGo | 级别 | 状态 |
|---|---|---|---|
| `transaction(fn)` | `db.Transaction(ctx, fn)` | L0 | ✅ |
| `startTrans/commit/rollback` | `db.Transaction` + `Tx` | L1 | ✅ |
| 嵌套事务（savepoint） | `Tx.Transaction` 自动 savepoint | L0 | ✅ |
| `query($sql)` | `conn.Query(ctx, sql, args...)` | L1 | ✅ |
| `execute($sql)` | `conn.Exec(ctx, sql, args...)` | L1 | ✅ |
| `raw($sql)` | 直接用 `Conn` | L2 | 🔵 |

### 1.8 模型关联查询

| TP | RiseGo | 级别 | 状态 |
|---|---|---|---|
| `with($relation)` | `.With("posts")` / `.With("posts.comments")` | L0 | ✅ |
| `withCount` | `.WithCount("posts")` | L0 | ✅ |
| `withSum` / `withMax` / `withMin` / `withAvg` | `.WithSum/WithMax/WithMin/WithAvg(rel, col)` | L0 | ✅ |
| `withJoin` | 用 `.Join()` + `With()` | L2 | ⚠️ |
| `withSearch` | `.Search(map[string]string)` | L1 | ✅ （模型上定义 `SearchXxx`；未知字段静默跳过） |
| `withAttr` | `.Hidden/Visible/Append` 部分覆盖 | L2 | ⚠️ |
| `relation($name)` | 见模型关联 | L0 | ✅ |

### 1.9 JSON / 特殊类型

| TP | RiseGo | 级别 | 状态 |
|---|---|---|---|
| `field('data->name')` | `.Field("data->>name")` 原样透传 | L0 | ✅ |
| `json($field, $op, $val)` | `.WhereRaw("data @> $1", json)` | L2 | ⚠️ |
| `jsonFieldType` | — | L3 | ❌ |
| PG `OnConflict`（upsert） | `.OnConflict(cols...).DoUpdate(m)` / `.DoNothing()` | L0 | ✅ （含 `DoUpdateWhere`；MySQL 走 ON DUPLICATE KEY） |
| PG 数组 `@>` / `&&` | `.WhereRaw` | L2 | ⚠️ |

---

## 二、ORM 模型（`orm.Model[T]`）

| 能力 | TP | RiseGo | 状态 |
|---|---|---|---|
| 定义 | 类 + `$table/$pk` | 结构体 + `db` tag + `TableName()` | ✅ |
| `Get` | `User::get(1)` | `.Where("id",1).Find()` | ✅ |
| `All` / `Select` | `User::all()` | `.Select()` | ✅ |
| `Create` | `User::create([...])` | `.Create(&u)` / `u.Save()` | ✅ |
| `Save` | `$u->save()` | `u.Save()`（脏检查） | ✅ |
| `Delete` | `$u->delete()` | `u.Delete()` | ✅ |
| 自动时间戳 | `$autoWriteTimestamp` | 嵌入 `orm.Timestamps` | ✅ |
| 软删除 | `SoftDelete` | 嵌入 `orm.SoftDeletes` | ✅ |
| `withTrashed` / `onlyTrashed` | 同名 | `.WithTrashed()` / `.OnlyTrashed()` | ✅ |
| `restore` | `$u->restore()` | `u.Restore()` | ✅ |
| 获取器 | `getXxxAttr` | `GetXxxAttr()` + `Attr()` | ✅ |
| 修改器 | `setXxxAttr` | `SetXxxAttr()` + `SetAttr()` | ✅ |
| 虚拟字段 | `append` | `Append()` + 自动进 `ToMap()` | ✅ |
| `hidden/visible` | 同名 | `.Hidden()` / `.Visible()` | ✅ |
| `toArray` | 同名 | `ToMap()` | ✅ |
| 类型转换 | `$type` | `cast:"json,array,datetime,bool"` | ✅ |
| 模型事件（10 个） | `before_write` 等 | 接口式 10 钩子 | ✅ |
| `HasOne` | 同名 | `orm.HasOne[T]` | ✅ |
| `HasMany` | 同名 | `orm.HasMany[T]` | ✅ |
| `BelongsTo` | 同名 | `orm.BelongsTo[T]` | ✅ |
| `BelongsToMany` | 同名 | `orm.BelongsToMany[T]` | ✅ |
| `HasManyThrough` | 同名 | `orm.HasManyThrough[T]` | ✅ |
| `MorphOne` / `MorphMany` | 同名 | `orm.MorphOne[T]` / `MorphMany[T]` | ✅ |
| `MorphTo` | 同名 | — | 🔵 ADR-18 明确不做 |
| 预载 `With` | 同名 | `.With()` 每层一次 IN | ✅ |
| 嵌套预载 | `with('a.b.c')` | `.With("a.b.c")` | ✅ |
| `WithCount` | 同名 | `.WithCount()` | ✅ |
| 查询范围 `scope` | `scopeXxx` | `.Scope("a,b")` / `.ScopeArgs("a", 7)` | ✅ （立即执行；拼错名在 Select/Count/Find/Paginate 上都会报错） |
| 全局查询范围 `globalScope` | `$globalScope` 属性 | 模型声明 `GlobalScopes() []string`，所有查询自动应用；`WithoutGlobalScopes()` 单次跳过 | ✅ |
| 搜索器 `search` | `searchXxxAttr` | `SearchXxx(q, value, all)` | ✅ （与 TP 一致：无对应搜索器的键静默跳过） |
| `Collection` | 同名 | `Collection[T]`：Filter/Reject/Each/Chunk/Sort/First/Last + 包级 Map/Pluck/Sum/GroupBy/PluckMap | ✅ |
| `Paginate` | 同名 | `.Paginate(cur, size)` | ✅ |

---

## 三、路由与控制器

| 能力 | TP | RiseGo | 状态 |
|---|---|---|---|
| 注册 | `Route::get/post/...` | `app.Get/Post/Put/Delete/Patch/Any` | ✅ |
| 分组 | `Route::group` | `app.Group(prefix, fn)` | ✅ |
| 分组中间件 | `->middleware()` | `.Middleware(...)` | ✅ |
| 资源路由 | `Route::resource` | `.Resource(path, rise.Resource{...})`（七动作）；`ResourceOnly`/`ResourceExcept` | ✅ |
| MISS | `Route::miss` | `app.Miss(...)` | ✅ |
| 命名 + 反查 | `->name()` / `url()` | `.Name()` / `app.URL()` | ✅ |
| 变量规则 | `:name` | `:name` | ✅ |
| 可选变量 | `[:name]` | —（未实现，勿按 TP 语义迁移；见 full-review-plan-v1.0 Y1） | ❌ |
| 405 / OPTIONS | 自动 | 同 | ✅ |
| 域名路由 | `Route::domain` | `Domain(name, fn)`：精确 / `*.example.com` 泛子域 / `*` 兜底；`PanDomain()`、`DomainSuffix()` | ✅ |
| 控制器绑定（TP bind + 动作） | `Route::bind` | `app.Bind("/blog", &Blog{})`：动作方法批量注册到前缀（GetXxx=GET、其余=任意动词），snake_case 路径，自动命名 `blog.read` | ✅ |
| 注解路由 | `@route` | 代码生成 `route:gen` | 🔵 ADR-17 |
| 路由缓存 | `route_check_cache` | — | 🔵 P4 平台能力替代 |
| 多模块自动解析 | `/index/user/read` | `/index/user/read/id/1` 自动解析，支持 default_module/deny_module_list/url_convert | ✅ |
| 伪静态后缀 | `url_html_suffix` | 三态语义（html / "" / false），支持 `html\|shtml` 多后缀 | ✅ |
| `url_convert` | 驼峰↔下划线 | `UserInfo` ↔ `/user_info`；关闭后区分大小写 | ✅ |

---

## 四、请求 / 响应 / 控制器方法

| 能力 | TP | RiseGo | 状态 |
|---|---|---|---|
| 请求上下文 | `$this->request` | `c *rise.Context` | ✅ |
| `input()` | 同名 | `c.Input()` / `InputInt` / `InputString` | ✅ |
| 参数合并优先级 | path < get < body < route | query < body < routeVars | ✅ |
| `param/get/post` | 同名 | `c.Param/Query/Post` | ✅ |
| `isGet/isPost/isAjax` | 同名 | 同名 | ✅ |
| `ip()` | 同名 | `c.IP()` | ✅ |
| `header()` | 同名 | `c.GetHeader()` | ✅ |
| `file()` | 同名 | `c.File()` | ✅ |
| 参数绑定 | `request()->bind()` | `c.Bind(&struct)` | ✅ |
| 响应协商 | return 什么输出什么 | 同（`Negotiate`） | ✅ |
| `success()` | 同名 | `c.Success(msg, url, wait)` | ✅ |
| `error()` | 同名 | `c.Error(msg, url, wait)` | ✅ |
| `result()` | 同名 | `c.Result(data, code, msg)` | ✅ |
| `redirect()` | 同名 | `c.Redirect(url, code)` | ✅ |
| `fetch/assign` | 同名 | `c.View(name, data)`（无 assign，直接传） | ⚠️ |
| `validate()` | 同名 | `c.Validate(rules, scene)` | ✅ |
| 表单令牌 `token/checkToken` | 同名 | `csrf.Middleware()` 全站防护（失败 403）；验证器 `token` 规则 + `c.Validate` 自动接线；`{token}` 模板标签 + `c.View` 自动注入令牌；`csrf.Refresh` 显式轮换。令牌会话内稳定（Django 式，TP 5.1 每次重建会互踢多标签页，刻意不同） | ✅ |
| 请求缓存 `cache(ttl)` | 同名 | `reqcache.Middleware(store, ttl)`：GET/HEAD 响应缓存，`X-Rise-Cache` 头标记命中（值 HIT） | ✅ |
| 签名 Cookie `cookie('name')` | 同名 | `c.Cookie(name)`（验签）/ `c.SetCookie(name, v)` / `c.DeleteCookie(name)` / `c.CookieJar()`；密钥 `app.key`（环境变量 APP_KEY 兜底），Boot 弱密钥拒绝启动、未配置告警降级为不签名；`cookie.path/domain/secure/samesite` 可配 | ✅ |
| JSON/Text/HTML/Download | 同名 | `rise.JSON/Text/HTML/Download` | ✅ |

---

## 五、模板（`view/thinktpl`）

| 标签 | TP | RiseGo | 状态 |
|---|---|---|---|
| 变量输出 | `{$var}` / `{$a.b.0}` | 同 | ✅ |
| 过滤器链 | `{$v\|default='x'\|raw}` | 同 | ✅ |
| 函数调用 | `{:func()}` | 同 | ✅ |
| 三元 / 算术 | `{$a ? b : c}` / `{$a+$b}` | 不支持的表达式显式报错（不再静默输出空） | ❌ 未支持但会报错 |
| 系统变量 | `{$Think.get.id}` | 显式报错，提示在控制器里取值 | ❌ 未支持但会报错 |
| `volist` | 含 `offset/length/mod/empty` | offset/length/empty 已实现；mod 显式拒绝 | ✅ |
| `foreach` | 同 | 同 | ✅ |
| `if/elseif/else` | 同 | 同（中缀表达式解析器） | ✅ |
| `switch/case/default` | 同 | 同 | ✅ |
| `for` | 同 | 同（`seq`，上限 10000） | ✅ |
| 比较 `eq/neq/gt/lt/egt/elt` | 同 | 同 | ✅ |
| `heq/nheq` | 同 | 同（严格类型比较，`1` ≠ `"1"`） | ✅ |
| `in/notin/between/notbetween` | 同 | 同（`value="1,2,3"` 字面量或 `$变量`） | ✅ |
| `empty/notempty` | 同 | 同 | ✅ |
| `present/notpresent/defined/notdefined` | 同 | 同（`present` 非空串；`defined` 仅判存在） | ✅ |
| `include` | 同 | 同 | ✅ |
| `extend/block` | 同 | 同（编译期展开） | ✅ |
| `literal` | 同 | 同 | ✅ |
| 注释 | `{//}` `{/* */}` | 同 | ✅ |
| 模板编译缓存 | 同 | 非 dev 模式编译一次长期缓存；dev 模式每请求重编译（热更新） | ✅ |
| `assign` | 同 | — | 🔵 数据应在控制器准备 |
| `load/import/css/js` | 同 | — | 🔵 用原生 `<link>` / `<script>` |
| `php` | 同 | — | 🔵 安全隐患，ADR 明确不做 |
| `url` | 同 | `{url name="post.read" id="$post.id" tab="info"}`，编译成 `url` 模板函数走注入的 builder（Boot 时绑 `app.URL`） | ✅ |
| 自定义标签库 | `taglib` | `thinktpl.TagLib` 接口 + `WithTagLib` / App 选项 `WithTemplateTagLibs`；自闭合与闭合标签，`Runner.VarExpr` 作用域取值、`CompileBody` 带 binds 编译内部源码；属性白名单与重名编译期报错 | ✅ |

---

## 六、验证器

| 能力 | 状态 |
|---|---|
| 规则字符串 `require\|max:25` | ✅ |
| 场景 `Scene` | ✅ |
| 自定义消息 `Message` | ✅ |
| 字段别名 `Label` | ✅ |
| 自定义规则 `Extend` / `ExtendMessage` | ✅ |
| 批量校验 `CheckAll` | ✅ |
| 结构体 tag 轨道 `validate.Struct`/`StructAll`/`FromStruct` | ✅ 规则串复用轨道 A（unique/token/Extend/Message/Label/Scene 全可用）；键取 json tag 名或 Go 字段名；`validate`/`label` 两个 tag；按声明顺序校验；嵌入结构体展平（键冲突 fail-fast）；配置错误显式报错 |

### 规则清单（TP 50+ → RiseGo 36）

| 已实现 | 缺失 |
|---|---|
| require, number, integer, float, boolean, email, mobile, array, accepted, date, dateFormat, url, ip, json, string, alpha, alphaNum, alphaDash, in, notIn, between, length, max, min, gt, egt, lt, elt, eq, regex, confirm, yes, false, **unique**（查库）、**chs/chsAlpha/chsAlphaNum/chsDash**、**after/before/expire**、**different**、**requireIf/requireWith**、**file/fileExt/fileMime/fileSize**、**method**（HTTP 方法白名单）、**activeUrl**（DNS 解析）、**allowIp/denyIp**（CIDR 网段）、**token**（CSRF 令牌，`UseToken`/`c.Validate` 注入基准值） | — |

---

## 七、横切组件

| 组件 | 能力 | 状态 |
|---|---|---|
| cache | memory/file/redis、`Get/Set/Delete/Has/Clear/Increment` | ✅ |
| cache | `Remember`（读缓存回源） | ✅ |
| cache | `Tag`（标签批量失效）：`cache.Tag(store, "tag").Set/Clear/Remember`，装饰器实现跨三驱动 | ✅ |
| session | memory/file/redis、`Get/Set/Delete/Clear/Destroy` | ✅ |
| session | `Flash`/`GetFlash`/`AllFlash`/`Reflash`/`HasFlash` | ✅ |
| cookie | `http/cookie`：签名（HMAC-SHA256）、`Value/Forever/Delete/Get`、常量时间比较 | ✅ |
| cookie | 签名密钥强度校验（≥32 字节） | ✅ |
| upload | `Ext/Open/Save/Validate/HashName/StampName` | ✅ |
| upload | `Validate` 含 MIME 内容嗅探（防改扩展名的 webshell） | ✅ |
| lang | YAML 语言包、点语法、`{name}`/`:name` 占位符、Accept-Language 协商、回退链 | ✅ |
| event | `Listen/Fire`、优先级、Once、通配、Cancel；app_begin 已挂接请求链路 | ✅ |
| event | 模型事件（10 钩子） | ✅ |
| paginate | JSON + HTML、窗口分页条 | ✅ |
| log | 分级、按日分文件、JSON、`With` | ✅ |
| log | 慢 SQL 告警（`db/instrument` Observer + `database.slow_threshold`） | ✅ |
| exception | 调试错误页 | ✅ |
| exception | Trace 面板（开发期 HTML 浮层，`trace.Middleware`） | ✅ **框架约定**：`app.trace: true` + debug 时 Boot 自动挂载（应用需 blank import `rise/trace`；未导入或非 debug 有启动告警）。面板默认只显示表名，`database.log_sql: true` 时显示 SQL 原文（与日志联动） |
| exception | pprof（`http/pprof.Middleware`，`/debug/pprof/*`，默认关闭） | ✅ |

---

## 八、CLI

| 命令 | 状态 |
|---|---|
| `rise new` | ✅ |
| `rise run` | ✅ |
| `rise route:list` | ✅ |
| `rise route:gen` | ✅ |
| `rise make:controller` | ✅ |
| `rise make:model` | ✅ |
| `rise db:inspect` | ✅ |
| `rise make:validate` | ✅ |
| `rise make:middleware` | ✅ |
| `rise make:command` | ✅ |
| `rise clear` | ✅ |
| `rise version` | ✅ |

---

## 九、汇总

| 域 | 覆盖率 | 关键缺口 |
|---|---|---|
| 查询构造器 | ~97% | — |
| ORM 模型 | ~99% | 事件钩子细节 |
| 路由 | ~99% | — |
| 请求/响应 | ~96% | — |
| 模板 | ~96% | `assign`（数据应在控制器准备，设计取舍） |
| 验证器 | ~98% | — |
| 横切 | ~99% | — |
| CLI | ~100% | — |

> 本表最后更新：2026-12-07（第八批次：Cursor、Alias；第九批次：Replace 插入；第十批次：自定义标签库 `thinktpl.TagLib`。查询构造器、路由域与模板标签库关键缺口清零）
