// Package binding 把请求参数绑定到结构体。
//
// 它不做校验，只做类型转换——校验属于 validate 层（M5）。
//
//	type CreateUser struct {
//	    Name  string `form:"name"`
//	    Age   int    `form:"age"`
//	    Tags  []string
//	}
//
//	var req CreateUser
//	if err := c.Bind(&req); err != nil { ... }
package binding

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"unicode"
)

// Struct 把参数表绑定到 dest（必须是非 nil 的结构体指针）。
//
// 字段名来源优先级：form tag → json tag → 字段名转蛇形。
// 未在 data 中出现的字段保持零值；类型不匹配返回错误并指出字段名。
func Struct(data map[string]any, dest any) error {
	rv := reflect.ValueOf(dest)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return fmt.Errorf("binding: dest must be a non-nil pointer, got %T", dest)
	}
	elem := rv.Elem()
	if elem.Kind() != reflect.Struct {
		return fmt.Errorf("binding: dest must point to a struct, got %T", dest)
	}

	t := elem.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		if f.PkgPath != "" { // 未导出
			continue
		}

		key := fieldKey(f)
		if key == "-" {
			continue
		}

		raw, ok := data[key]
		if !ok {
			continue
		}

		fv := elem.Field(i)
		if err := setValue(fv, raw); err != nil {
			return fmt.Errorf("binding: field %s: %w", f.Name, err)
		}
	}
	return nil
}

func fieldKey(f reflect.StructField) string {
	if v := f.Tag.Get("form"); v != "" {
		return v
	}
	if v := f.Tag.Get("json"); v != "" {
		if i := strings.IndexByte(v, ','); i >= 0 {
			v = v[:i]
		}
		if v != "" {
			return v
		}
	}
	return Snake(f.Name)
}

func setValue(fv reflect.Value, raw any) error {
	// 指针字段：有值就分配
	if fv.Kind() == reflect.Pointer {
		if raw == nil {
			return nil
		}
		if fv.IsNil() {
			fv.Set(reflect.New(fv.Type().Elem()))
		}
		return setValue(fv.Elem(), raw)
	}

	if raw == nil {
		fv.SetZero()
		return nil
	}

	switch fv.Kind() {
	case reflect.String:
		fv.SetString(toString(raw))

	case reflect.Bool:
		b, err := toBool(raw)
		if err != nil {
			return err
		}
		fv.SetBool(b)

	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := toInt(raw)
		if err != nil {
			return err
		}
		if fv.OverflowInt(n) {
			return fmt.Errorf("value %d overflows %s", n, fv.Type())
		}
		fv.SetInt(n)

	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := toInt(raw)
		if err != nil {
			return err
		}
		if n < 0 {
			return fmt.Errorf("negative value %d for unsigned %s", n, fv.Type())
		}
		fv.SetUint(uint64(n))

	case reflect.Float32, reflect.Float64:
		f, err := toFloat(raw)
		if err != nil {
			return err
		}
		fv.SetFloat(f)

	case reflect.Slice:
		return setSlice(fv, raw)

	default:
		// 已经是同类型（例如从 JSON body 解码而来），直接赋值
		rv := reflect.ValueOf(raw)
		if rv.Type().AssignableTo(fv.Type()) {
			fv.Set(rv)
			return nil
		}
		return fmt.Errorf("unsupported target type %s", fv.Type())
	}
	return nil
}

func setSlice(fv reflect.Value, raw any) error {
	rv := reflect.ValueOf(raw)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		// 单个值 → 单元素切片
		elem := reflect.New(fv.Type().Elem()).Elem()
		if err := setValue(elem, raw); err != nil {
			return err
		}
		out := reflect.MakeSlice(fv.Type(), 0, 1)
		fv.Set(reflect.Append(out, elem))
		return nil
	}

	out := reflect.MakeSlice(fv.Type(), 0, rv.Len())
	for i := range rv.Len() {
		elem := reflect.New(fv.Type().Elem()).Elem()
		if err := setValue(elem, rv.Index(i).Interface()); err != nil {
			return err
		}
		out = reflect.Append(out, elem)
	}
	fv.Set(out)
	return nil
}

func toString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	default:
		return fmt.Sprint(x)
	}
}

func toBool(v any) (bool, error) {
	switch x := v.(type) {
	case bool:
		return x, nil
	case string:
		return strconv.ParseBool(x)
	case float64:
		return x != 0, nil
	case int:
		return x != 0, nil
	case int64:
		return x != 0, nil
	case uint:
		return x != 0, nil
	case uint8:
		return x != 0, nil
	case uint16:
		return x != 0, nil
	case uint32:
		return x != 0, nil
	case uint64:
		return x != 0, nil
	}
	return false, fmt.Errorf("cannot convert %T to bool", v)
}

func toInt(v any) (int64, error) {
	switch x := v.(type) {
	case int:
		return int64(x), nil
	case int64:
		return x, nil
	case uint:
		return int64(x), nil
	case uint64:
		return int64(x), nil
	case float64:
		return int64(x), nil
	case string:
		return strconv.ParseInt(strings.TrimSpace(x), 10, 64)
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	}
	return 0, fmt.Errorf("cannot convert %T to int", v)
}

func toFloat(v any) (float64, error) {
	switch x := v.(type) {
	case float64:
		return x, nil
	case float32:
		return float64(x), nil
	case int:
		return float64(x), nil
	case int64:
		return float64(x), nil
	case uint:
		return float64(x), nil
	case uint8:
		return float64(x), nil
	case uint16:
		return float64(x), nil
	case uint32:
		return float64(x), nil
	case uint64:
		return float64(x), nil
	case string:
		return strconv.ParseFloat(strings.TrimSpace(x), 64)
	}
	return 0, fmt.Errorf("cannot convert %T to float", v)
}

// Snake 把 Go 字段名转成参数名（对应 ThinkPHP 的 url_convert）。
func Snake(s string) string {
	if s == "" {
		return ""
	}
	runes := []rune(s)
	var b strings.Builder
	b.Grow(len(s) + 4)

	for i, r := range runes {
		if !unicode.IsUpper(r) {
			b.WriteRune(r)
			continue
		}
		if i > 0 {
			prev := runes[i-1]
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
				b.WriteByte('_')
			}
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}
