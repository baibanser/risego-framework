# RiseGo

> 用 Go 复刻 ThinkPHP 5.1 的心智模型，而不是翻译它的代码。

**状态：M0（API 形态验证）已完成，尚未进入 M1。**

- 运行时：Go 1.27+ / PostgreSQL 18
- 模块：`github.com/baibanser/risego-framework`
- 许可证：Apache-2.0（拟）
- 上游规划：[`docs/risego-plan-v1.0.md`](../docs/risego-plan-v1.0.md)

---

## 这是什么

一个全栈 Web 框架，目标是让写了多年 ThinkPHP 5.1 的团队**换语言不换思维**：

| 你现在写 | RiseGo 里写 |
|---|---|
| `Db::name('user')->where('id', 1)->find()` | `db.Name("user").Where("id", 1).Find(&u)` |
| `User::get(1)` / `$user->save()` | `orm.Of[User](conn).Where("id", 1).Find()` / `u.Save()` |
| `input('id')` | `c.Input("id")` |
| `return ['a' => 1]`（自动 JSON） | `return map[string]any{"a": 1}` |
| `Route::get('/x', 'index/User/read')` | `app.Get("/x", user.Read)` |

不复用、不翻译任何 PHP 代码，只对齐 **API 名称、参数顺序、行为语义**。

## 当前进度

M0 只做了一件事：**在写正式框架前，用 4 个 spike 验证 API 形态**，避免定型后返工。

| Spike | 验证内容 | 结论 |
|---|---|---|
| S1 | `orm.Model[T]` 链式 + 泛型 CRUD + 嵌入 Base | 形态成立，但 `Find()` 必须返回 `*T` |
| S2 | `Where(any, ...any)` 八种变参 | 成立，需引入 `db.Cond` 处理括号分组 |
| S3 | 控制器反射注册 + 路由匹配 | 注册 4.9µs/控制器；但 `reflect.Value.Call` 慢 1000 倍 |
| S4 | 响应协商 `(any, error)` | 成立，与 TP 行为一致 |

详细评审记录：[`docs/m0-review.md`](docs/m0-review.md)

## 跑起来

```bash
# 全部测试
go test ./...

# 竞态检测
go test -race ./...

# 基准
go test -run=XXX -bench=. -benchmem .

# 四个 spike（每个都是可运行的最小示例）
go run ./spikes/s1_orm
go run ./spikes/s2_where
go run ./spikes/s3_router
go run ./spikes/s4_response
```

## 目录

```
.
├── app.go             # App：路由表 + 中间件栈 + 统一异常处理
├── context.go         # *rise.Context：请求上下文（替代 $this->request）
├── controller.go      # 控制器方法扫描与注册
├── errors.go          # HttpError / Abort
├── group.go           # 路由分组
├── response.go        # 响应协商（return 什么就输出什么）
├── internal/radix/    # 匹配内核（M2 替换为压缩前缀树）
├── db/                # 连接抽象 + 查询构造器
│   └── mock/          # M0 录音式驱动，M3 由 pgx 实现同一接口
├── orm/               # Model[T] + 元数据 + Base
├── spikes/            # 4 个可运行的形态验证程序
└── docs/              # M0 评审记录
```

## 设计原则

1. **心智同构，语法 Go 化** —— 同名、同参数序、同返回语义优先。
2. **魔术只在启动期** —— 运行时零反射分析，只有查表与调用。
3. **显式优于隐式** —— 请求状态经 `*Context` 显式流转。
4. **平台能力替代框架配置** —— 编译期能解决的，不设开关。
5. **任何抽象都能漏底** —— `app.Handler()` 永远是一个 `http.Handler`。
