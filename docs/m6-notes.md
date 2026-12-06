# M6 · Think 模板引擎（第一批）

> 日期：2026-12-06 · 目标：复刻 ThinkPHP 模板语法（`{volist}` / `{$var}` / `{:func}`）

已完成：变量输出、过滤器链、函数调用、`volist` / `foreach` / `if` / 比较标签 / `empty` / `include` / `literal` / 注释、**`extend` / `block` 布局继承**。
待完成：`switch`、`for`、自定义标签、模板缓存预热。

---

## 一、核心决策：编译成 html/template，不自建引擎

```
{volist name="list" id="vo"}{$vo.name}{/volist}
        ↓ 词法 + AST
{{range $__idx, $vo := (get . "list")}}{{$vo := ...}}{{get $vo "name"}}{{end}}
        ↓ html/template
```

不自己写渲染引擎的理由很实际：自动转义、嵌套模板、`include`、上下文感知转义（URL / JS / CSS 里的转义规则不同）这些，`html/template` 已经做对了十年。自建等于重写一遍还大概率更差。

代价是**语义映射**要做扎实——这正是本模块的全部工作量。

---

## 二、作用域栈：最关键的一处

```html
{volist name="list" id="vo"}
  {$vo.name}
{/volist}
```

`{$vo.name}` 里的 `vo` 不是根数据的字段，而是循环变量。编译结果必须是：

```
{{get $vo "name"}}      ← 取模板变量
```
而不是

```
{{get . "vo.name"}}     ← 会取不到
```

所以编译器维护一个作用域栈：进入 `volist` 时把 `vo → $vo`、`i → $i` 压栈，退出时弹栈。`valueExpr()` 先查栈，命中就用模板变量，否则退回根数据 `.`。

**不做这件事，所有循环里的变量都会渲染成空**——而且不报错，只是静默输出空字符串，非常难查。

---

## 三、布局继承：编译期展开

```html
<!-- view/layout/base.html -->
<title>{block name="title"}默认标题{/block}</title>
{block name="content"}默认内容{/block}

<!-- view/index/index.html -->
{extend name="layout/base" /}
{block name="title"}{$title}{/block}
{block name="content"}<h1>正文</h1>{/block}
```

**不用 `html/template` 的 `{{define}}`/`{{template}}`。** 原因：同名 `define` 后解析的会覆盖先解析的，而模板加载顺序由目录遍历决定，不可控；`{{template}}` 也没有"子模板未覆盖时用默认值"的语义。

改成**编译期文本展开**：读到 `{extend}` 就加载父模板、用子模板的 block 替换同名 block，产出一份完整源码再交给编译器。顺序由子模板显式指定，行为完全可预测。

### 3.1 多层继承的关键：未覆盖时保留标签

`page → middle → base` 三层时，展开顺序是自底向上的：

```
base:   {block main}base{/block}
middle: {extend base}{block main}<div>{block inner}middle{/block}</div>{/block}
page:   {extend middle}{block inner}page{/block}
```

处理 `base` 时用的是 middle 的 blocks（只有 `main`）。如果此时把 `main` 内部的 `inner` 标签也摊平掉，page 就再也覆盖不了它了。

所以 `walkBlocks` 的回调返回 `(内容, 是否替换)` 两值：

- `(v, true)` → 替换整块
- `("", false)` → **保留原标签**

只有真正要替换时才吞掉标签；其余情况原样留给上一层。最后在 `Compile` 入口统一摊平残留标签（父模板被单独渲染时不该输出 `{block}`）。

### 3.2 循环继承要挡住

`a extends b, b extends a` 会让加载器无限递归。`compileWithExtend` 带一个 `seen` 集合，命中就报"循环继承"，而不是栈溢出。

---

## 四、转义策略：有意改变默认行为

| | ThinkPHP | RiseGo |
|---|---|---|
| `{$var}` | **不转义** | **转义** |
| 输出原始 HTML | 直接写 | `{$var\|raw}` |

TP 的默认不转义是 XSS 的主要来源之一。这里选择跟随 Go 的安全默认，把"不转义"变成显式选择。

这是 L2 级形变，必须写进迁移指南：**老模板里的富文本字段要加 `|raw`**，否则会显示成转义后的源码。

---

## 五、取值函数 `get`

TP 的 `.` 是"什么都能取"：数组键、对象属性、方法。Go 模板的 `.` 只认 map 键和导出字段，且缺键会输出 `<no value>`。

所以所有变量都编译成 `get <root> "path"`，由我们自己实现：

| 目标 | 支持 |
|---|---|
| `map[string]any` / `map[string]string` | ✅ |
| 结构体字段 | ✅ 大小写不敏感（`{$u.Nickname}` 与 `{$u.nickname}` 都行） |
| 指针接收者方法 | ✅ `{$page.HTML}` |
| 切片索引 | ✅ `{$list.0.name}` |
| 缺失 | 返回 `""`，输出空（与 TP 一致，不是 `<no value>`） |

方法查找必须在**解引用之前**试一次：`page.HTML` 是 `*Page` 的方法，一旦解引用成 struct 值就取不到了。

---

## 六、支持的语法

```
{$name}                       变量
{$user.nickname}              嵌套
{$list.0.title}               索引
{$name|default='游客'}         过滤器（可链式）
{$html|raw}                   不转义
{:date('Y-m-d', $time)}       函数调用

{volist name="list" id="vo" key="i"}...{/volist}    $i 从 1 开始
{foreach $list as $k=>$v}...{/foreach}
{if condition="$age gt 18"}...{elseif condition="..." /}...{else/}...{/if}
{eq name="x" value="1"}...{/eq}                      还有 neq/gt/lt/egt/elt
{empty name="list"}...{/empty}                       还有 notempty
{extend name="layout/base" /}                        布局继承
{block name="content"}...{/block}
{include file="public/header" /}
{literal}...{/literal}                               原样输出
{// 注释}  {/* 块注释 */}
```

`if` 的 condition 支持中缀表达式：`$a gt 1 and ($b eq 'x' or not $c)`，由一个小型递归下降解析器转成 Go 模板的前缀调用。

---

## 七、三个坑

### 6.1 函数参数必须加括号

Go 模板是前缀调用，参数边界靠空格判断：

```
date "Y-m-d" get . "t"      ✗  get 被当成了第二个参数，报 "wrong number of args"
date "Y-m-d" (get . "t")    ✓
```

`wrapExpr()` 负责这件事：表达式含空格且没有外层括号时补一对。所有拼接点（函数参数、比较、`empty`）都必须走它。

第一次跑测试时五个用例一起报 `wrong number of args for str: want 1 got 3`——就是这个原因。

### 7.2 `go/parser` 之外：`strings.Title` 已废弃

字段名首字母大写原本用 `strings.Title`，已被标记废弃，改成手写 `capitalize`。

### 7.3 CSS 的大括号被当成模板标签

```css
body { font: 15px/1.7 sans-serif; }
```

第一版把任何 `{...}` 都当标签解析，于是 `font:` 变成一个"未知标签"直接报错——所有带内联样式的页面 500。

修法：只认**已知标签名**（`volist`/`if`/`block`… 共 21 个），其余 `{...}` 原样写回。ThinkPHP 也是同样的处理方式。

注意写回时要用**未 trim 的原始内容**，否则 `{ font: ... }` 会变成 `{font: ...}`，虽然页面上看不出区别，但 diff 会无端变脏。

---

## 八、验证

| 用例 | 结果 |
|---|---|
| 变量 / 嵌套 / 索引 / 缺失 | ✅ |
| 结构体字段大小写不敏感 | ✅ |
| 过滤器链 / 函数调用 | ✅ |
| volist（序号从 1）+ 嵌套 | ✅ |
| foreach（key=>value） | ✅ |
| if / elseif / else、中缀条件 | ✅ |
| 比较标签、empty 标签 | ✅ |
| include、literal、注释 | ✅ |
| 变量自动转义 + `raw` | ✅ |
| 编译错误（未闭合 / 未知标签） | ✅ 有明确报错 |
| `extend` / `block` 基本继承、默认值保留 | ✅ |
| 多层继承（page → middle → base） | ✅ |
| 循环继承报错、父模板缺失报错 | ✅ |
| CSS/JS 大括号原样输出 | ✅ |
| HTTP 链路（`c.View` → HTML 响应） | ✅ |

`demo9` 实际输出确认过：

```
GET /page → <h1>RiseGo 模板示例</h1>
            <li>1. volist 循环</li> …
            共 3 条
```

---

## 九、尚未完成

| 能力 | 说明 |
|---|---|
| `{switch}` / `{for}` | TP 5.1 较少用 |
| 自定义标签 | `{mytag}` 注册机制 |
| 模板缓存 | 生产环境预热 + 文件变动检测 |
| 模板里的 `{$vo.name|default}` 嵌套取值 | 目前过滤器只作用于整个表达式 |

剩下的是锦上添花。核心语法（变量、循环、条件、布局、包含）已经齐了，足够迁移一个真实项目。

---

## 十、转义边界：什么该转，什么不该转（写迁移指南时补充）

默认转义是对的，但「框架自己构造的 HTML」不该被再转一次。

### 10.1 用 `template.HTML` 表达「已可信」

`Page.HTML()` 一开始返回 `string`，模板里 `{$page.HTML}` 输出成：

```html
&lt;ul class=&#34;pagination&#34;&gt;&lt;li&gt;...
```

页面直接显示源码。修法不是让用户写 `|raw`（每个分页条都要记得加，迟早漏），而是**让返回类型表达意图**：

```go
func (p *Page[T]) HTML() template.HTML
```

`html/template` 看到 `template.HTML` 就不转义。`ctx.View()` 早就这么做了，`Page.HTML()` 是漏掉的那一个。

现在的边界很清楚：

| 值 | 转义 | 来源 |
|---|---|---|
| `string` | ✅ | 数据库字段、用户输入、`Attr()` |
| `template.HTML` | ❌ | `ctx.View()`、`page.HTML()` |
| `{$x\|raw}` | ❌ | 用户显式声明 |

**模型字段一律当不可信**——它们来自数据库，而数据库里可能有用户提交的内容。

### 10.2 测试要断言真实标签，不是关键词

原来那条测试：

```go
if !strings.Contains(body, "pagination") { ... }
```

转义后是 `&lt;ul class=&#34;pagination&#34;&gt;`，**仍然包含 "pagination"**，所以测试通过、bug 存活。

改成断言未转义的标签：

```go
if !strings.Contains(body, `<ul class="pagination">`) { ... }
```

这条教训通用：**验证渲染结果时，断言的是「渲染出来的结构」，不是「出现过某个词」**。关键词断言对转义、编码、截断全都免疫不了。
