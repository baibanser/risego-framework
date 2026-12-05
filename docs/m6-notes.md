# M6 · Think 模板引擎（第一批）

> 日期：2026-12-06 · 目标：复刻 ThinkPHP 模板语法（`{volist}` / `{$var}` / `{:func}`）

已完成：变量输出、过滤器链、函数调用、`volist` / `foreach` / `if` / 比较标签 / `empty` / `include` / `literal` / 注释。
待完成：`extend` / `block` 布局继承、`switch`、`for`、自定义标签、模板缓存预热。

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

## 三、转义策略：有意改变默认行为

| | ThinkPHP | RiseGo |
|---|---|---|
| `{$var}` | **不转义** | **转义** |
| 输出原始 HTML | 直接写 | `{$var\|raw}` |

TP 的默认不转义是 XSS 的主要来源之一。这里选择跟随 Go 的安全默认，把"不转义"变成显式选择。

这是 L2 级形变，必须写进迁移指南：**老模板里的富文本字段要加 `|raw`**，否则会显示成转义后的源码。

---

## 四、取值函数 `get`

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

## 五、支持的语法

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
{include file="public/header" /}
{literal}...{/literal}                               原样输出
{// 注释}  {/* 块注释 */}
```

`if` 的 condition 支持中缀表达式：`$a gt 1 and ($b eq 'x' or not $c)`，由一个小型递归下降解析器转成 Go 模板的前缀调用。

---

## 六、两个坑

### 6.1 函数参数必须加括号

Go 模板是前缀调用，参数边界靠空格判断：

```
date "Y-m-d" get . "t"      ✗  get 被当成了第二个参数，报 "wrong number of args"
date "Y-m-d" (get . "t")    ✓
```

`wrapExpr()` 负责这件事：表达式含空格且没有外层括号时补一对。所有拼接点（函数参数、比较、`empty`）都必须走它。

第一次跑测试时五个用例一起报 `wrong number of args for str: want 1 got 3`——就是这个原因。

### 6.2 `go/parser` 之外：`strings.Title` 已废弃

字段名首字母大写原本用 `strings.Title`，已被标记废弃，改成手写 `capitalize`。

---

## 七、验证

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
| HTTP 链路（`c.View` → HTML 响应） | ✅ |

`demo9` 实际输出确认过：

```
GET /page → <h1>RiseGo 模板示例</h1>
            <li>1. volist 循环</li> …
            共 3 条
```

---

## 八、尚未完成

| 能力 | 说明 |
|---|---|
| `{extend}` / `{block}` | 布局继承，TP 项目大量使用 |
| `{switch}` / `{for}` | TP 5.1 较少用 |
| 自定义标签 | `{mytag}` 注册机制 |
| 模板缓存 | 生产环境预热 + 文件变动检测 |
| 模板里的 `{$vo.name|default}` 嵌套取值 | 目前过滤器只作用于整个表达式 |

`extend/block` 优先级最高——没有它，老项目的公共布局没法迁移。`html/template` 的 `{{define}}`/`{{template}}` 可以承接，但 TP 的 block 是"覆盖 + 保留默认"语义，需要一层映射。
