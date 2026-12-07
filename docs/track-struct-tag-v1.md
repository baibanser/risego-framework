# 结构体 tag 轨道（轨道 B）立项 v1

> 立项时间：2026-12-08 · 状态：v1 已交付 · 关联：`coverage-matrix.md` §六、
> `docs/full-review-plan-v1.0.md`（T10 收口时登记的唯一未排期功能缺口）、
> Rise 根规划 `risego-plan-v1.0.md` §10 双轨制

## 1. 背景与目标

全量审查 T10 收口时，coverage-matrix ❌ 11 项中唯一的**功能缺口**（其余为
有意降级）就是验证器的结构体 tag 轨道：规划文档 §10 定义了双轨制——轨道 A
（TP 风格规则字符串，迁移主路径）已交付，轨道 B（结构体 tag，新项目推荐）
未排期。本轨道单独立项补齐。

目标：规则写在 struct tag 上，规则语法与轨道 A 完全复用，一个引擎两套入口。

## 2. v1 交付内容

```go
type CreateUser struct {
    Name     string `validate:"require|max:25" label:"用户名"`
    Email    string `validate:"require|email|unique:user,email"`
    Password string `json:"password" validate:"require|min:6"`
    Confirm  string `json:"confirm"  validate:"require|confirm:password"`
}

err := validate.Struct(&req)          // 第一条错误
errs := validate.StructAll(&req)      // 全部错误

v, err := validate.FromStruct(&req)   // 提取后继续链式配置
v.UseDB(db).UseToken(t).Message("Email.unique", "邮箱已被注册")
err := v.CheckStruct(&req)            // 场景用法与 Check 相同
```

### API 面

| 入口 | 说明 |
|---|---|
| `Struct(s)` / `StructAll(s)` | 一步式校验 |
| `FromStruct(s)` | 提取规则 → `*Validator`，可继续 UseDB/UseToken/Message/Label/Scene |
| `(*Validator).CheckStruct(s, scene...)` / `CheckStructAll` | 复用已有验证器校验结构体（也接受轨道 A 构建的验证器） |

### 关键设计决策

1. **一个引擎，两套入口**：轨道 B 只做「tag → 规则表/数据表」的提取，
   Check/CheckAll/消息模板/规则函数全部复用轨道 A。`unique`、`token`、
   `Extend`、`Message`、`Label`、`Scene` 无需任何适配即生效。
2. **字段键约定**：默认键为 Go 字段名；字段带 json tag 时键取 json 名（与
   `Context.BindJSON` 负载键天然对齐）；`json:"-"` 回落字段名（不参与序列化
   不代表不参与校验）。跨字段规则（confirm/requireIf/different）的参数引用
   的是解析后的键，json 改名需同步。
3. **校验顺序**：按结构体字段声明顺序（`Validator.order`），错误顺序符合
   直觉；轨道 A 保持键排序不变。
4. **数据表含全部导出字段**：不带 `validate` tag 的字段也进数据表——跨字段
   规则需要读兄弟字段的值（`requireIf:role,admin` 场景）。
5. **嵌入结构体展平**：匿名嵌入（含指针嵌入）的字段按自身键参与校验；键
   冲突 fail-fast；未导出嵌入结构体（如 `sync.Mutex`）无 tag 时跳过，内部
   字段带 `validate` tag 时报错（reflect 只读标记使其值无法合法提取）。
6. **fail-fast 纪律**（与框架一致）：非结构体/nil/nil 指针报错；未导出字段
   携带 `validate` tag 报错（规则的意图无法落地，静默忽略等于校验失效）；
   键重复报错。
7. **空值语义与轨道 A 完全一致**：非 require 规则空值跳过、指针 nil 归空值。
   注意数值类型 `0` 不算空（沿用轨道 A 现行 isEmpty 口径，未随 TP 改）。

## 3. v1 边界（明确不做）

- 不支持嵌套命名结构体字段递归校验（`Profile Address`——按展平语义只有匿名
  嵌入参与，命名嵌套字段作为整体值传给规则，可配 `array`/自定义规则）。
- 不支持 `message` tag（用 `Message("Field.rule", ...)` 链式覆盖替代）。
- 不支持 scene tag（用 `Scene("edit", "Name", ...)` 声明式替代）。
- 缓存提取结果未做（验证不在请求热路径；与轨道 A 的规则串解析取舍一致）。

## 4. 验证

- `validate/struct_test.go` 10 个用例：基础规则/label、json 键 + confirm、
  全量错误声明序、指针与 nil、`validate:"-"` 跳过、fail-fast 四态、嵌入展平
  （含未导出嵌入两态）、FromStruct 链式（UseToken/Scene）、无 tag 字段进数据表。
- `scripts/check.sh` 11 项门禁全绿（含 staticcheck、-race、depcheck、scaffold 冒烟）。

## 5. 后续（v2 候选，未排期）

- `message` tag 与 scene tag（若实际使用中链式覆盖嫌繁琐）。
- 命名嵌套结构体字段的递归校验（参考 go-playground/validator 的 dive 语法）。
- 提取结果缓存（按 reflect.Type 缓存规则表，若出现验证密集场景再评估）。
