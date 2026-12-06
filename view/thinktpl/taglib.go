package thinktpl

import (
	"fmt"
	"strings"
)

// 自定义标签库：对应 TP 的 think\template\TagLib 机制。
//
// 内置标签（volist/if/eq/...）覆盖的是 TP 官方 Cx 标签库；标签库扩展
// 解决的是「项目自己的常用结构想写成标签」的需求——比如把侧栏组件、
// 分页条封成一个 {my:widget}，模板里一处声明处处复用。
//
// 与 TP 一致的两个分类：
//
//	自闭合标签  {badge text="$status" /}   → 处理函数拿到属性，返回整段输出
//	闭合标签    {panel title="x"}...{/panel} → 处理函数拿到属性与原始内部源码，
//	                                            用 Runner.CompileBody 编译内部内容
//
// 处理函数返回的是 Go 模板片段（可混排 HTML 与 {{...}} 指令），编译期
// 写进产物，随模板一起被 html/template 转义——自定义标签不会绕过转义。

// TagLib 是自定义标签库的接口。实现它并经引擎的 WithTagLib 注册后，
// 库内标签与内置标签同等参与编译（未知标签仍是原样输出 CSS/JS）。
type TagLib interface {
	// Name 库名，仅用于错误信息定位（如「demo 库的 badge 标签」）。
	Name() string

	// Tags 返回标签定义表，键是标签名（大小写不敏感，编译期统一转小写）。
	Tags() map[string]Tag
}

// Tag 定义标签库中的一个标签。
type Tag struct {
	// Attrs 是允许的属性名白名单。非 nil 时，模板里出现白名单之外的
	// 属性直接编译报错——静默忽略会让「写错了但能跑」的模板混进生产。
	// nil 表示不校验，由处理函数自行把关（适合属性完全动态的标签）。
	Attrs []string

	// Close 声明这是闭合标签（{name}...{/name}）。false 为自闭合。
	Close bool

	// Handler 编译标签。
	//
	//	自闭合标签：body 为空串。
	//	闭合标签：body 是标签内部的原始 TP 源码（未编译）。
	//
	// 返回值整体替换标签（含闭合标签）写进编译产物。
	Handler func(r *Runner, attrs map[string]string, body string) (string, error)
}

// Runner 是传给标签处理函数的编译辅助，包装了编译器当前的作用域。
type Runner struct {
	c *Compiler
}

// VarExpr 把变量路径编译成 Go 模板表达式，遵循当前作用域：
//
//	$vo.name   在循环内  → get $vo "name"   （取循环变量）
//	$user.name 在顶层    → get . "user.name"（取根数据）
//
// 路径非法时记录编译错误并返回空串，与内置标签行为一致。
// 返回的表达式需要自己包进 {{ }} 才会执行。
func (r *Runner) VarExpr(path string) string {
	return r.c.valueExpr(path)
}

// CompileBody 编译闭合标签的内部源码，返回可直接拼进返回值的模板片段。
//
// binds 声明标签引入的变量（键是 TP 变量名，值是 Go 模板表达式），
// 内部源码里对这些变量的引用按循环变量解析。例如绑定 {"vo": "$vo"}
// 后，内部 {$vo.title} 编译成 get $vo "title" 而不是从根数据取。
//
// 编译错误（含未闭合标签）原样返回，处理函数应把 err 透传给调用方。
func (r *Runner) CompileBody(src string, binds map[string]string) (string, error) {
	sub := &Compiler{
		scopes: append([]map[string]string(nil), r.c.scopes...),
		libs:   r.c.libs,
	}

	if len(binds) > 0 {
		sub.pushScope()
		for name, expr := range binds {
			sub.bind(name, expr)
		}
	}

	sub.scan(src)
	if sub.err != nil {
		return "", sub.err
	}
	if len(sub.stack) > 0 {
		return "", fmt.Errorf("thinktpl: 标签 %q 未闭合", sub.stack[len(sub.stack)-1].name)
	}
	return sub.out.String(), nil
}

// libTable 把标签库列表摊平成「小写标签名 → 定义」，并做注册期校验：
// 与内置标签重名、跨库重名、缺 Handler 都在编译入口一次性报出来，
// 而不是等到某个模板恰好用到才炸。
func libTable(libs []TagLib) (map[string]Tag, error) {
	if len(libs) == 0 {
		return nil, nil
	}

	out := make(map[string]Tag)
	for _, lib := range libs {
		if lib == nil {
			return nil, fmt.Errorf("thinktpl: 标签库为 nil")
		}
		libName := lib.Name()
		if libName == "" {
			return nil, fmt.Errorf("thinktpl: 标签库缺少 Name（注册类型 %T）", lib)
		}
		tags := lib.Tags()
		if len(tags) == 0 {
			return nil, fmt.Errorf("thinktpl: 标签库 %q 未声明任何标签", libName)
		}

		for tag, def := range tags {
			key := strings.ToLower(strings.TrimSpace(tag))
			switch {
			case key == "":
				return nil, fmt.Errorf("thinktpl: 标签库 %q 存在空标签名", libName)
			case knownTags[key]:
				return nil, fmt.Errorf("thinktpl: 标签库 %q 的标签 {%s} 与内置标签重名", libName, key)
			case strings.HasPrefix(key, "/"):
				return nil, fmt.Errorf("thinktpl: 标签库 %q 的标签名 %q 不能以 / 开头（闭合标签由 Close 声明）", libName, tag)
			case def.Handler == nil:
				return nil, fmt.Errorf("thinktpl: 标签库 %q 的标签 {%s} 缺少 Handler", libName, key)
			}
			if _, dup := out[key]; dup {
				return nil, fmt.Errorf("thinktpl: 标签 {%s} 被多个标签库声明", key)
			}
			out[key] = def
		}
	}
	return out, nil
}

// validateLibAttrs 按白名单校验标签属性。
// Attrs 为 nil 时跳过校验（由处理函数自行把关）。
func validateLibAttrs(tag string, attrs map[string]string, allowed []string) error {
	if allowed == nil {
		return nil
	}

	set := make(map[string]bool, len(allowed))
	for _, a := range allowed {
		set[strings.ToLower(a)] = true
	}
	for k := range attrs {
		if !set[strings.ToLower(k)] {
			return fmt.Errorf("标签 {%s} 不支持属性 %q（支持 %s）",
				tag, k, strings.Join(allowed, "/"))
		}
	}
	return nil
}
