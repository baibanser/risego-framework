package orm

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// 支持的转换类型（对应 ThinkPHP 模型的 $type 属性）。
const (
	CastJSON      = "json"      // jsonb / text ↔ map、slice、struct
	CastArray     = "array"     // 逗号分隔的 text ↔ []string
	CastTimestamp = "timestamp" // 数据库存 Unix 秒
	CastDatetime  = "datetime"  // 数据库存 "2006-01-02 15:04:05"
	CastBool      = "bool"      // 数据库存 0/1
)

// castDecode 把数据库值转换成字段类型。
// 返回 handled=false 表示该 kind 不认识，交回通用 setField 处理。
func castDecode(kind string, raw any, dst reflect.Value) (handled bool, err error) {
	if raw == nil {
		dst.SetZero()
		return true, nil
	}

	switch kind {
	case CastJSON:
		return true, decodeJSON(raw, dst)

	case CastArray:
		return true, decodeArray(raw, dst)

	case CastTimestamp:
		n, err := toInt64E(raw)
		if err != nil {
			return true, err
		}
		t := time.Unix(n, 0)
		if dst.Type() == timeType {
			dst.Set(reflect.ValueOf(t))
			return true, nil
		}
		if dst.Type() == timePtrType {
			dst.Set(reflect.ValueOf(&t))
			return true, nil
		}
		return true, fmt.Errorf("timestamp cast needs time.Time field, got %s", dst.Type())

	case CastDatetime:
		switch v := raw.(type) {
		case time.Time:
			if dst.Type() == timeType {
				dst.Set(reflect.ValueOf(v))
				return true, nil
			}
		case string, []byte:
			t, err := parseTime(toString(raw))
			if err != nil {
				return true, err
			}
			if dst.Type() == timeType {
				dst.Set(reflect.ValueOf(t))
				return true, nil
			}
		}
		return true, fmt.Errorf("cannot cast %T to datetime", raw)

	case CastBool:
		n, err := toInt64E(raw)
		if err != nil {
			if b, ok := raw.(bool); ok {
				if dst.Kind() != reflect.Bool {
					return true, fmt.Errorf("bool cast needs a bool field, got %s", dst.Type())
				}
				dst.SetBool(b)
				return true, nil
			}
			return true, err
		}
		if dst.Kind() != reflect.Bool {
			// cast 标错字段类型时必须报错而不是 panic：
			// 配置错误发生在启动期/请求期，panic 会打穿整个请求。
			return true, fmt.Errorf("bool cast needs a bool field, got %s", dst.Type())
		}
		dst.SetBool(n != 0)
		return true, nil
	}
	return false, nil
}

// castEncode 把字段值转换成可写入数据库的形式。
func castEncode(kind string, src reflect.Value) (any, error) {
	switch kind {
	case CastJSON:
		if src.Kind() == reflect.Pointer && src.IsNil() {
			return nil, nil
		}
		raw, err := json.Marshal(src.Interface())
		if err != nil {
			return nil, err
		}
		// 返回 []byte：pgx 会按目标列的 jsonb 类型编码，传 string 会被当成 text 而报类型不符
		return raw, nil

	case CastArray:
		if src.Kind() != reflect.Slice {
			return nil, fmt.Errorf("array cast needs a slice, got %s", src.Type())
		}
		parts := make([]string, src.Len())
		for i := range src.Len() {
			parts[i] = fmt.Sprint(src.Index(i).Interface())
		}
		return strings.Join(parts, ","), nil

	case CastTimestamp:
		if t, ok := src.Interface().(time.Time); ok {
			return t.Unix(), nil
		}
		return nil, fmt.Errorf("timestamp cast needs time.Time, got %s", src.Type())

	case CastDatetime:
		if t, ok := src.Interface().(time.Time); ok {
			return t.Format("2006-01-02 15:04:05"), nil
		}
		return nil, fmt.Errorf("datetime cast needs time.Time, got %s", src.Type())

	case CastBool:
		if src.Kind() != reflect.Bool {
			return nil, fmt.Errorf("bool cast needs a bool field, got %s", src.Type())
		}
		if src.Bool() {
			return 1, nil
		}
		return 0, nil
	}
	return src.Interface(), nil
}

func decodeJSON(raw any, dst reflect.Value) error {
	// pgx 的 jsonb 可能直接给出 map/slice，也可能给出 []byte
	if assignable(raw, dst) {
		dst.Set(reflect.ValueOf(raw))
		return nil
	}

	var data []byte
	switch v := raw.(type) {
	case []byte:
		data = v
	case string:
		data = []byte(v)
	default:
		encoded, err := json.Marshal(v)
		if err != nil {
			return err
		}
		data = encoded
	}

	target := dst
	if dst.Kind() == reflect.Pointer {
		if dst.IsNil() {
			dst.Set(reflect.New(dst.Type().Elem()))
		}
		target = dst.Elem()
	}
	return json.Unmarshal(data, target.Addr().Interface())
}

func decodeArray(raw any, dst reflect.Value) error {
	if dst.Kind() != reflect.Slice {
		return fmt.Errorf("array cast needs a slice field, got %s", dst.Type())
	}
	if s, ok := raw.([]string); ok {
		out := reflect.MakeSlice(dst.Type(), len(s), len(s))
		for i, v := range s {
			elem := out.Index(i)
			if err := setField(elem, v); err != nil {
				return err
			}
		}
		dst.Set(out)
		return nil
	}

	text := strings.TrimSpace(toString(raw))
	if text == "" {
		dst.Set(reflect.MakeSlice(dst.Type(), 0, 0))
		return nil
	}

	parts := strings.Split(text, ",")
	out := reflect.MakeSlice(dst.Type(), 0, len(parts))
	for _, p := range parts {
		elem := reflect.New(dst.Type().Elem()).Elem()
		if err := setField(elem, strings.TrimSpace(p)); err != nil {
			return err
		}
		out = reflect.Append(out, elem)
	}
	dst.Set(out)
	return nil
}

var timeLayouts = []string{
	"2006-01-02 15:04:05",
	"2006-01-02T15:04:05Z07:00",
	time.RFC3339,
	"2006-01-02",
}

func parseTime(s string) (time.Time, error) {
	for _, layout := range timeLayouts {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("cannot parse time %q", s)
}

func assignable(raw any, dst reflect.Value) bool {
	if raw == nil || !dst.CanSet() {
		return false
	}
	rv := reflect.ValueOf(raw)
	if rv.Type().AssignableTo(dst.Type()) {
		return true
	}
	return dst.Kind() == reflect.Pointer && rv.Type().AssignableTo(dst.Type().Elem())
}

func toInt64E(v any) (int64, error) {
	switch x := v.(type) {
	case int64:
		return x, nil
	case int32:
		return int64(x), nil
	case int:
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
	return 0, fmt.Errorf("cannot convert %T to int64", v)
}
