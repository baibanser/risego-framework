# M5 · 输入与输出（进行中）

> 日期：2026-12-06 · 目标：验证器、分页、上传、Session、Cache

已完成：验证器、分页、上传。
待完成：Session、Cache（都需要驱动抽象，放在下一批）。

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

## 五、剩余

| 能力 | 说明 |
|---|---|
| Session | cookie / file / redis 驱动，`c.Session()` |
| Cache | memory / file / redis 驱动，`cache.Get/Set` 带 TTL |
| 验证器补充 | `unique`（需查库）、`activeUrl`、批量错误输出格式 |

Session 与 Cache 共用同一套「驱动接口 + 默认实例」模式，可以一起做。
