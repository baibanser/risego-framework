package orm

import (
	"fmt"
	"reflect"
)

var anyType = reflect.TypeOf((*any)(nil)).Elem()

// Attr 按列名读取字段值，并套用获取器与类型转换。
//
//	u.Nickname          // 原始值，不触发获取器
//	u.Attr("nickname")  // 触发 GetNicknameAttr
//
// 这是 Go 与 ThinkPHP 的一处必要偏离：Go 不允许拦截字段访问，
// 所以「属性读取自动套获取器」只能降级为显式调用。
func (b *Base) Attr(column string) any {
	rv, mt, ok := b.reflect()
	if !ok {
		return nil
	}

	if idx, ok := mt.ColIndex[column]; ok {
		return b.attrOf(rv, mt, mt.Fields[idx])
	}
	// 虚拟字段（只存在于获取器里，没有对应列）
	if gi, ok := mt.Getters[column]; ok {
		return callMethod(rv, gi, nil)
	}
	return nil
}

// SetAttr 按列名写字段值，并套用修改器与类型转换。
func (b *Base) SetAttr(column string, v any) error {
	rv, mt, ok := b.reflect()
	if !ok {
		return errNotBound
	}

	idx, exists := mt.ColIndex[column]
	if !exists {
		return fmt.Errorf("orm: unknown column %q", column)
	}
	f := mt.Fields[idx]
	fv := rv.Field(f.Index)

	// 修改器先跑
	if si, ok := mt.Setters[column]; ok {
		v = callMethod(rv, si, v)
	}

	if f.Cast != "" {
		if handled, err := castDecode(f.Cast, v, fv); handled {
			return err
		}
	}
	return setField(fv, v)
}

// ToMap 把模型转成 map（对应 ThinkPHP 的 toArray）。
//
// 会依次应用：可见/隐藏过滤 → 获取器 → 追加字段。
// 直接用于 JSON 响应时，等价于 TP 的模型输出。
func (b *Base) ToMap() map[string]any {
	rv, mt, ok := b.reflect()
	if !ok {
		return nil
	}

	out := make(map[string]any, len(mt.Fields)+len(b.appended))

	for _, f := range mt.Fields {
		if len(b.visible) > 0 && !b.visible[f.Column] {
			continue
		}
		if b.hidden[f.Column] {
			continue
		}
		out[f.Column] = b.attrOf(rv, mt, f)
	}

	// WithCount 的统计字段：posts → posts_count
	for name, n := range b.counts {
		out[name+"_count"] = n
	}

	// WithSum 系的聚合字段：orders_sum_amount / orders_max_amount …
	// 键里已经带了函数与字段名，直接输出即可（与 TP 的命名一致）
	for key, v := range b.aggs {
		out[key] = v
	}

	// 已预载的关联：With("posts") 的结果以关联名输出，与 TP 的 toArray 一致。
	// 只输出「已经加载」的——惰性加载入口是 Relation()，这里保持零查询语义。
	// 虚拟字段同款约束：visible 是白名单语义，关联同样受它管辖。
	for name, v := range b.relations {
		if len(b.visible) > 0 && !b.visible[name] {
			continue
		}
		if b.hidden[name] {
			continue
		}
		out[name] = relationToOutput(v)
	}

	// 虚拟字段：只有获取器、没有对应列。
	//
	// ThinkPHP 的 toArray() 会把 getStatusTextAttr 定义的 status_text 一并输出，
	// 这里对齐——否则模板里 {$vo.status_text} 永远是空，而且不报错。
	// visible 是白名单语义，虚拟字段同样受它约束。
	for col, gi := range mt.Getters {
		if _, isColumn := mt.ColIndex[col]; isColumn {
			continue
		}
		if len(b.visible) > 0 && !b.visible[col] {
			continue
		}
		if b.hidden[col] {
			continue
		}
		out[col] = callMethod(rv, gi, nil)
	}

	for _, col := range b.appended {
		if b.hidden[col] {
			continue
		}
		if gi, ok := mt.Getters[col]; ok {
			out[col] = callMethod(rv, gi, nil)
		}
	}
	return out
}

// Hidden 在输出时隐藏指定列（实例级）。
func (b *Base) Hidden(columns ...string) *Base {
	if b.hidden == nil {
		b.hidden = map[string]bool{}
	}
	for _, c := range columns {
		b.hidden[c] = true
	}
	return b
}

// Visible 只输出指定列（实例级），优先级高于 Hidden。
func (b *Base) Visible(columns ...string) *Base {
	if b.visible == nil {
		b.visible = map[string]bool{}
	}
	for _, c := range columns {
		b.visible[c] = true
	}
	return b
}

// Append 在输出时追加虚拟字段（实例级），取值来自同名获取器。
func (b *Base) Append(columns ...string) *Base {
	b.appended = append(b.appended, columns...)
	return b
}

// ── 内部 ────────────────────────────────────────────────────────────

func (b *Base) reflect() (reflect.Value, *meta, bool) {
	if b.owner == nil {
		return reflect.Value{}, nil, false
	}
	rv := reflect.ValueOf(b.owner).Elem()
	return rv, metaOf(rv.Type()), true
}

// relationToOutput 把关联值转成可 JSON 序列化的形态：
// 切片逐项转换，单条模型递归 ToMap（未嵌入 Base 的模型原样输出）。
func relationToOutput(v any) any {
	if v == nil {
		return nil
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		out := make([]any, 0, rv.Len())
		for i := range rv.Len() {
			item := rv.Index(i)
			if item.Kind() == reflect.Pointer && item.IsNil() {
				out = append(out, nil)
				continue
			}
			out = append(out, modelToOutput(item.Interface()))
		}
		return out
	case reflect.Pointer:
		if rv.IsNil() {
			return nil
		}
		return modelToOutput(v)
	}
	return v
}

// modelToOutput 单个模型：实现 ToMap 的递归转换，否则原样输出。
func modelToOutput(m any) any {
	if tm, ok := m.(interface{ ToMap() map[string]any }); ok {
		return tm.ToMap()
	}
	return m
}

// attrOf 读取一个字段并套用获取器。
func (b *Base) attrOf(rv reflect.Value, mt *meta, f fieldMeta) any {
	raw := rv.Field(f.Index).Interface()
	if gi, ok := mt.Getters[f.Column]; ok {
		return callMethod(rv, gi, raw)
	}
	return raw
}

// callMethod 调用 GetXxxAttr / SetXxxAttr 约定方法。
//
// 参数与返回值统一按 any 传递：Go 无法表达可变签名，
// 固定成 (any) any 反而让实现者少纠结。
func callMethod(rv reflect.Value, methodIndex int, arg any) any {
	var in reflect.Value
	if arg == nil {
		in = reflect.Zero(anyType)
	} else {
		in = reflect.ValueOf(arg)
	}

	out := rv.Addr().Method(methodIndex).Call([]reflect.Value{in})
	if len(out) != 1 {
		return nil
	}
	return out[0].Interface()
}
