package cache

import (
	"encoding/json"
	"fmt"
	"strconv"
)

// 类型标签：让缓存能原样取回 int / bool 等基础类型，
// 而不是像纯 JSON 那样全部退化成 float64。
const (
	tNil    = "n"
	tString = "s"
	tInt    = "i"
	tUint   = "u"
	tFloat  = "f"
	tBool   = "b"
	tBytes  = "x"
	tJSON   = "j"
)

// encode 把值编码成「类型标签 + 字节」。
//
// 基础类型精确保留；结构体/映射/切片走 JSON，
// 取回时是通用的 map/slice——缓存里存结构体不保证还原成原类型。
func encode(v any) (string, []byte, error) {
	switch x := v.(type) {
	case nil:
		return tNil, nil, nil
	case string:
		return tString, []byte(x), nil
	case bool:
		if x {
			return tBool, []byte("1"), nil
		}
		return tBool, []byte("0"), nil
	case []byte:
		return tBytes, x, nil
	case int:
		return tInt, strconv.AppendInt(nil, int64(x), 10), nil
	case int8:
		return tInt, strconv.AppendInt(nil, int64(x), 10), nil
	case int16:
		return tInt, strconv.AppendInt(nil, int64(x), 10), nil
	case int32:
		return tInt, strconv.AppendInt(nil, int64(x), 10), nil
	case int64:
		return tInt, strconv.AppendInt(nil, x, 10), nil
	case uint:
		return tUint, strconv.AppendUint(nil, uint64(x), 10), nil
	case uint8:
		return tInt, strconv.AppendInt(nil, int64(x), 10), nil
	case uint16:
		return tInt, strconv.AppendInt(nil, int64(x), 10), nil
	case uint32:
		return tUint, strconv.AppendUint(nil, uint64(x), 10), nil
	case uint64:
		return tUint, strconv.AppendUint(nil, x, 10), nil
	case float64:
		return tFloat, strconv.AppendFloat(nil, x, 'g', -1, 64), nil
	case float32:
		return tFloat, strconv.AppendFloat(nil, float64(x), 'g', -1, 32), nil
	}

	raw, err := json.Marshal(v)
	if err != nil {
		return "", nil, fmt.Errorf("cache: encode: %w", err)
	}
	return tJSON, raw, nil
}

// decode 还原值。
func decode(tag string, data []byte) (any, error) {
	switch tag {
	case tNil:
		return nil, nil
	case tString:
		return string(data), nil
	case tBool:
		return len(data) == 1 && data[0] == '1', nil
	case tBytes:
		out := make([]byte, len(data))
		copy(out, data)
		return out, nil
	case tInt:
		n, err := strconv.ParseInt(string(data), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("cache: decode int: %w", err)
		}
		return n, nil
	case tUint:
		n, err := strconv.ParseUint(string(data), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("cache: decode uint: %w", err)
		}
		return n, nil
	case tFloat:
		f, err := strconv.ParseFloat(string(data), 64)
		if err != nil {
			return nil, fmt.Errorf("cache: decode float: %w", err)
		}
		return f, nil
	case tJSON:
		var out any
		if err := json.Unmarshal(data, &out); err != nil {
			return nil, fmt.Errorf("cache: decode json: %w", err)
		}
		return out, nil
	}
	return nil, fmt.Errorf("cache: unknown type tag %q", tag)
}
