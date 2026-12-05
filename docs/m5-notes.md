# M5 · 输入与输出（进行中）

> 日期：2026-12-06 · 目标：验证器、分页、上传、Session、Cache

已完成：验证器、分页、上传、缓存、会话。M5 全部完成。

---

## 一、验证器

### 1.1 形态沿用 TP

```go
v := validate.New(map[string]any{
	"name":  "require|max:20",
	"age":   "require|integer|between:1,120",
	"email": []string{"require", "email"},
}).Label("name", "用户名").Message("name.require", "请填写用户名")

if err := v.Check(c.All()); err != nil {
	return nil, rise.Abort(422, err.Error())
}
```

覆盖 30 条规则：`require / accepted / number / integer / float / boolean / string / array / email / url / ip / mobile / alpha / alphaNum / alphaDash / length / max / min / between / in / notIn / confirm / date / dateFormat / gt / egt / lt / elt / regex / json`。

### 1.2 三个设计决定

**规则用字符串，因为它是心智的一部分。**
`"require|max:20"` 这种写法一眼能看懂，也方便从配置文件或数据库里读。代价是需要解析——所以含 `|` 的正则必须用切片形式 `[]string{"regex:^a|b$"}`，并在文档里说清楚。

**空值跳过非 require 规则。**
和 TP 一致：字段没传时，只检查 `require`，其余规则跳过。否则「可选字段留空」会被 `email`、`integer` 之类规则误杀。

**`max` / `min` 对数字比数值，对字符串比长度。**
这是 TP 的语义，也是最符合直觉的：`max:5` 作用在 `"abc"` 上是"最长 5 个字"，作用在 `18` 上是"不超过 5"。中文按字符数算，不按字节——`TestMaxMinLengthVsNumber` 专门守这一条。

### 1.3 一个必须写进文档的行为

`Rules` 是 `map[string]any`，**校验顺序由字段名字典序决定，不是声明顺序**。

```
rules = {name: require, email: require}
data  = {}
→ 第一个错误是「邮箱不能为空」，因为 email 排在 name 前面
```

这不是 bug，是 map 的固有属性。需要固定优先级时用场景：

```go
v.Scene("create", "name", "email")   // 切片，顺序稳定
v.Check(data, "create")
```

端到端测试里同时验证了这两种行为，避免以后有人"顺手改成按声明顺序"。

---

## 二、分页

```go
page, err := orm.Of[User](conn).Where("status", 1).Paginate(page, 15)
page.WithContext(c.URL.Path, c.URL.Query())

return page.ToMap()    // JSON：data + total + per_page + current_page + last_page
// 或
return page.HTML()     // <ul class="pagination">…</ul>
```

### 2.1 两个细节

**第一页不携带 `page` 参数。** `/user` 而不是 `/user?page=1` —— 少一个参数，也避免同一内容有两个 URL（对 SEO 和缓存都更友好）。

**分页条只显示「首尾 + 当前前后两页」。** 100 页时不会渲染 100 个 `<li>`，中间用省略号。窗口算法有测试守着条目上限。

### 2.2 HTML 结构对齐 Bootstrap

```html
<ul class="pagination">
  <li class="disabled"><span>«</span></li>
  <li><a href="/user?page=1">1</a></li>
  <li class="active"><span>2</span></li>
  ...
</ul>
```

当前页是 `<span>` 不是 `<a>`——这条也有测试（`TestHTMLEscaping`），因为把当前页渲染成可点链接是分页组件最常见的低级错误。

---

## 三、上传

```go
f, err := c.File("avatar")
if err != nil { return nil, rise.Abort(422, err.Error()) }

path, err := f.Save("storage/avatar", "",
	upload.AllowExt(".jpg", ".png"),
	upload.MaxSize(2<<20))
```

### 3.1 安全相关的三条

1. **文件名只保留 `Base` 部分。** `../../etc/passwd.png` → `passwd.png`。路径穿越是上传功能第一位的攻击面。
2. **`name` 为空时生成随机名 + 原扩展名。** 用 `crypto/rand`，避免时间戳碰撞与枚举。
3. **扩展名白名单在 `Save` 时校验，不是 `Parse` 时。** 因为不同业务对同一字段的允许类型可能不同；把校验放在写入点，调用方必须显式声明。

写失败时删除半个文件（`io.Copy` 出错后 `os.Remove`），不留垃圾。

### 3.2 没做的

- **内容嗅探**：目前只校验扩展名。真正的防护应该读文件头判断真实类型（`http.DetectContentType`），并拒绝"扩展名是 .png 实际是 PHP"的情况。
- **图片处理**：缩略图、尺寸校验。
- **分片上传**：大文件。

这些在 M5 之后按需补，不是框架核心。

---

## 四、端到端验证

`m5_test.go` 用 `risetest` 走完整链路：

| 用例 | 断言 |
|---|---|
| 表单 → 校验失败 | 422 + 中文提示带字段别名 |
| 场景顺序 | `Scene("create", "name", "email")` 时 name 先报错 |
| 表单 → 绑定 → 返回 | 200 + JSON 含提交值 |
| 分页 JSON | total/current_page/last_page 正确 |
| 分页 HTML | 含 `ul.pagination`、下一页链接、当前页非链接 |

---

## 五、缓存

```go
cache.Set(ctx, "user:1", user, 10*time.Minute)
v, ok, _ := cache.Get(ctx, "user:1")
n, _ := c.Cache().Increment(ctx, "visits", 1)
v, _ := cache.Remember(ctx, "hot", time.Minute, func() (any, error) { ... })
```

三种驱动：`memory` / `file` / `redis`，在 `config/cache.yaml` 里切换，代码不动。

### 5.1 为什么不用纯 JSON

纯 JSON 存取会把 `int` 变成 `float64`：

```
Set("uid", 1) → Get("uid") → 1.0    // 类型断言 int 会失败
```

所以加了一层类型标签（`i` 整型、`b` 布尔、`s` 字符串、`j` JSON…），基础类型原样还原；
结构体仍然走 JSON，取回是 `map[string]any`——**缓存里存结构体不保证还原成原类型**，
这条写进了包文档。

### 5.2 内存驱动也必须编码

第一版内存驱动直接存 `any`（不编码），结果：

| 驱动 | `Get("u")` 返回 |
|---|---|
| memory | `user{...}` |
| file / redis | `map[string]any{...}` |

同一份代码，开发环境（memory）类型断言成功，上生产（redis）就 panic。这不是性能优化能换来的东西，所以内存驱动也走编解码——**驱动必须可互换，行为差异比几微秒更贵**。

### 5.3 redis 的整数特殊处理

其余类型带类型标签，整数存**纯十进制**：

```
SET key "i1"    → INCRBY 会报错 "value is not an integer"
SET key "1"     → INCRBY 正常
```

代价是 `Get` 需要判断「首字节是不是标签」；收益是 `Increment` 能用 Redis 原生的 `INCRBY`，多实例下也是原子的。

文件驱动的 `Increment` 只有进程内锁，**跨进程不保证原子**——文档里写清楚了。

### 5.4 `Clear` 不碰别人的数据

`FLUSHDB` 会清空整个库。改成 `SCAN` 前缀 + 批量 `DEL`，只删本框架写入的键。
代价是 O(N) 扫描，但 `Clear` 本来就是低频运维操作。

---

## 六、会话

```go
s := c.Session()
s.Set("uid", 1)
uid := s.Get("uid")
s.Destroy()
```

服务端存储（memory / file / redis），客户端只拿一个随机 ID（32 位 hex，`crypto/rand`），
Cookie 强制 `HttpOnly`。

### 6.1 Commit 必须在写响应体之前

`Set-Cookie` 只有在 `WriteHeader` 之前设置才生效。所以 `App.ServeHTTP` 的顺序是：

```
handler → commitSession → 写响应（成功/错误都在这之后）
```

错误路径也会提交会话——否则"登录失败要保留表单内容"这种需求做不了。

未修改的会话也会续期（`dirty=false` 时仍写一次），避免用户一直在操作却被登出。

### 6.2 数字别退化成 float64

文件/Redis 存储走 JSON，默认解码会把 `uid=1` 变成 `float64(1)`。
用 `json.Decoder.UseNumber` + 归一化（整数字面量 → `int64`，其余 → `float64`），
保证 `s.Get("uid").(int64)` 能成功。

这个坑和缓存的类型标签是同一件事：**跨进程边界就要考虑类型保真**。

### 6.3 销毁

`Destroy()` 删服务端数据 + 下发 `MaxAge=-1` 的 Cookie。两者必须成对，只删一边会出现
"本地还留着 ID，服务端已经找不到"的悬空会话。

---

## 七、依赖变化

引入 `github.com/redis/go-redis/v9` 后，直接依赖变成三个：

```
gopkg.in/yaml.v3
github.com/jackc/pgx/v5
github.com/redis/go-redis/v9
```

这打破了之前"只依赖 pgx + yaml"的克制，是有意的取舍：Redis 是缓存与会话最常见的生产选择，
让用户自己接线不如内建。不用 Redis 的项目不会因此多下载什么——驱动只在 `driver: redis` 时创建。

---

## 八、剩余（M5 之后）

| 能力 | 说明 |
|---|---|
| 验证器补充 | `unique`（需查库）、`activeUrl`、批量错误输出格式 |
| 缓存标签 | `cache.Tags()` 批量失效 |
| 会话 flash | 一次性消息（下一次请求后自动清除） |
