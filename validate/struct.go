// 轨道 B：结构体 tag 绑定校验。
//
//	type CreateUser struct {
//	    Name     string `validate:"require|max:25" label:"用户名"`
//	    Email    string `validate:"require|email"`
//	    Password string `validate:"require|min:6"`
//	    Confirm  string `validate:"require|confirm:password"`
//	}
//
//	if err := validate.Struct(&req); err != nil { ... }
//
// 规则语法与轨道 A（New + Check）完全一致，因此 unique 查库、token 令牌、
// Extend 自定义规则、Message/Label/Scene 链式配置全部可用——唯一的差别
// 是规则来源从 map 换成 struct tag。
//
// 字段键约定：
//
//   - 默认键为 Go 字段名（Name → "Name"）；
//   - 若字段带 json tag，键取 json 名（`json:"user_name"` → "user_name"），
//     与 Context.BindJSON 的负载键天然对齐；
//   - 跨字段规则的参数引用兄弟字段的键（confirm:password 引用的就是
//     Password 字段解析出的键），json tag 改名后注意同步。
//
// 两个 tag：validate（规则串，"-" 表示不校验）、label（错误提示里的字段别名）。
package validate

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
)

const (
	tagValidate = "validate"
	tagLabel    = "label"
)

// Struct 用结构体 tag 里的规则校验 s，返回第一条错误。
//
//	s 非（指针指向的）结构体、字段配置有误时同样返回错误——
//	校验被悄悄跳过比直接报错危险，这一点与轨道 A 一致。
func Struct(s any) error {
	v, err := FromStruct(s)
	if err != nil {
		return err
	}
	return v.CheckStruct(s)
}

// StructAll 用结构体 tag 里的规则校验 s，返回全部错误（批量场景用）。
func StructAll(s any) []*ValidationError {
	v, err := FromStruct(s)
	if err != nil {
		return []*ValidationError{{Rule: "struct", Message: err.Error()}}
	}
	return v.CheckStructAll(s)
}

// FromStruct 从结构体 tag 提取规则与字段别名，构建验证器。
//
// 返回的验证器可继续链式配置（UseDB/UseToken/Message/Label/Scene），
// 再用 CheckStruct/CheckStructAll 校验结构体实例：
//
//	v, err := validate.FromStruct(&req)
//	if err != nil { ... }
//	v.UseDB(db).Message("Email.unique", "邮箱已被注册")
//	if err := v.CheckStruct(&req); err != nil { ... }
//
// 规则、别名的提取规则见包注释「字段键约定」。
func FromStruct(s any) (*Validator, error) {
	rules := Rules{}
	labels := map[string]string{}
	var order []string

	err := walkStruct(s, func(_ reflect.StructField, _ []int, key, rulesTag, labelTag string) {
		if labelTag != "" {
			labels[key] = labelTag
		}
		if rulesTag != "" && rulesTag != "-" {
			rules[key] = rulesTag
			order = append(order, key)
		}
	})
	if err != nil {
		return nil, err
	}

	return &Validator{
		rules:    rules,
		messages: map[string]string{},
		labels:   labels,
		scenes:   map[string][]string{},
		order:    order,
	}, nil
}

// CheckStruct 校验结构体实例，返回第一条错误。
//
// 规则来自验证器已有配置（FromStruct 构建的规则表，或轨道 A 的 New），
// 数据来自 s 的导出字段；场景用法与 Check 相同。
func (v *Validator) CheckStruct(s any, scene ...string) error {
	data, err := structData(s)
	if err != nil {
		return &ValidationError{Rule: "struct", Message: err.Error()}
	}
	return v.Check(data, scene...)
}

// CheckStructAll 校验结构体实例，返回全部错误（批量场景用）。
func (v *Validator) CheckStructAll(s any, scene ...string) []*ValidationError {
	data, err := structData(s)
	if err != nil {
		return []*ValidationError{{Rule: "struct", Message: err.Error()}}
	}
	return v.CheckAll(data, scene...)
}

// structFieldVisit 是 walkStruct 对每个导出字段的回调。
// f 是字段元信息，index 是从根结构体出发的字段索引全路径（嵌入结构体
// 展平后 f.Index 只是相对路径，取值必须用全路径），key 是该字段在规则
// 表/数据表里的键，rulesTag/labelTag 是原始 tag 值。
type structFieldVisit func(f reflect.StructField, index []int, key, rulesTag, labelTag string)

// walkStruct 遍历 s（或其指向的结构体）的全部导出字段，嵌套的匿名
// 结构体字段被展平（键冲突视为配置错误，fail-fast）。
//
// 未导出字段默认跳过，但若携带 validate tag 则报错——规则的意图无法
// 落地，静默忽略等于校验失效。未导出的嵌入结构体同理：其内部字段
// 无法合法取值（reflect 只读标记），只要含 validate tag 就报错。
func walkStruct(s any, visit structFieldVisit) error {
	t, err := structType(s)
	if err != nil {
		return err
	}
	seen := map[string]string{}
	var walk func(t reflect.Type, prefix string, base []int) error
	walk = func(t reflect.Type, prefix string, base []int) error {
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			index := append(append([]int{}, base...), i)

			// 匿名嵌入结构体：展平，字段按自身键参与校验
			if f.Anonymous {
				ft := f.Type
				if ft.Kind() == reflect.Ptr {
					ft = ft.Elem()
				}
				if ft.Kind() == reflect.Struct {
					if f.PkgPath != "" {
						// 未导出嵌入结构体（如 sync.Mutex）：正常跳过；
						// 但内部字段无法取值，携带 validate tag 即配置错误
						if name, has := findValidateTag(ft, f.Name); has {
							return fmt.Errorf(
								"validate: 未导出嵌入结构体 %s 的字段 %s 携带 validate tag——其值无法提取，请使用导出的嵌入类型或去掉 tag",
								f.Name, name)
						}
						continue
					}
					if err := walk(ft, prefix, index); err != nil {
						return err
					}
					continue
				}
			}

			rulesTag := f.Tag.Get(tagValidate)
			if f.PkgPath != "" {
				if rulesTag != "" && rulesTag != "-" {
					return fmt.Errorf("validate: 字段 %s%s 未导出，但携带 validate tag——规则无法执行，请导出该字段或去掉 tag",
						prefix, f.Name)
				}
				continue
			}

			key, err := fieldKey(f)
			if err != nil {
				return err
			}
			if _, dup := seen[key]; dup {
				return fmt.Errorf("validate: 字段键 %q 重复（%s%s 与 %s%s），请检查 json tag 或字段命名",
					key, prefix, seen[key], prefix, f.Name)
			}
			seen[key] = f.Name
			visit(f, index, key, rulesTag, f.Tag.Get(tagLabel))
		}
		return nil
	}
	return walk(t, "", nil)
}

// findValidateTag 检查 t（含其嵌入结构体）是否有字段携带 validate tag，
// 返回首个命中字段的名字。用于判定未导出嵌入结构体是否可安全跳过。
func findValidateTag(t reflect.Type, prefix string) (string, bool) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.Anonymous && f.Type.Kind() == reflect.Struct {
			if name, ok := findValidateTag(f.Type, prefix+"."+f.Name); ok {
				return name, true
			}
			continue
		}
		if tag := f.Tag.Get(tagValidate); tag != "" && tag != "-" {
			return prefix + "." + f.Name, true
		}
	}
	return "", false
}

// structData 把 s 的导出字段展开成数据表（键约定同规则提取）。
//
// 全部导出字段都会进表，而不只带 validate tag 的字段——confirm、
// different、requireIf 等跨字段规则需要读兄弟字段的值。
func structData(s any) (map[string]any, error) {
	rv, err := structValue(s)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	err = walkStruct(s, func(_ reflect.StructField, index []int, key, _, _ string) {
		out[key] = valueOf(rv.FieldByIndex(index))
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// structType 校验 s 是（指针指向的）结构体并返回其类型。
func structType(s any) (reflect.Type, error) {
	if s == nil {
		return nil, errors.New("validate: 结构体为 nil，无法提取规则")
	}
	t := reflect.TypeOf(s)
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil, fmt.Errorf("validate: 期望结构体，得到 %s——结构体 tag 校验只接受 struct 或 *struct", t.Kind())
	}
	return t, nil
}

// structValue 解引用到结构体值。
func structValue(s any) (reflect.Value, error) {
	if s == nil {
		return reflect.Value{}, errors.New("validate: 结构体为 nil，无法提取数据")
	}
	rv := reflect.ValueOf(s)
	for rv.Kind() == reflect.Ptr {
		if rv.IsNil() {
			return reflect.Value{}, errors.New("validate: 结构体指针为 nil，无法提取数据")
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return reflect.Value{}, fmt.Errorf("validate: 期望结构体，得到 %s", rv.Kind())
	}
	return rv, nil
}

// fieldKey 解析字段的键：json tag 名优先，无 json tag 用字段名。
// json:"-" 回落字段名（不参与序列化不代表不参与校验）。
func fieldKey(f reflect.StructField) (string, error) {
	name := f.Name
	if j := f.Tag.Get("json"); j != "" {
		base := j
		if i := strings.IndexByte(j, ','); i >= 0 {
			base = j[:i]
		}
		if base != "" && base != "-" {
			name = base
		}
	}
	return name, nil
}

// valueOf 解开指针/接口，nil 返回 nil（交给 isEmpty 判空）。
func valueOf(v reflect.Value) any {
	for v.Kind() == reflect.Ptr || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	return v.Interface()
}
