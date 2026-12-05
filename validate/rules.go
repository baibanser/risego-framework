package validate

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ruleFunc 是单条规则的实现：返回 true 表示通过。
type ruleFunc func(value any, args []string, data map[string]any) bool

var ruleSet = map[string]ruleFunc{
	"require":    ruleRequire,
	"accepted":   ruleAccepted,
	"number":     ruleNumber,
	"integer":    ruleInteger,
	"float":      ruleFloat,
	"boolean":    ruleBoolean,
	"string":     ruleString,
	"array":      ruleArray,
	"email":      ruleEmail,
	"url":        ruleURL,
	"ip":         ruleIP,
	"mobile":     ruleMobile,
	"alpha":      ruleAlpha,
	"alphaNum":   ruleAlphaNum,
	"alphaDash":  ruleAlphaDash,
	"length":     ruleLength,
	"max":        ruleMax,
	"min":        ruleMin,
	"between":    ruleBetween,
	"in":         ruleIn,
	"notIn":      ruleNotIn,
	"confirm":    ruleConfirm,
	"date":       ruleDate,
	"dateFormat": ruleDateFormat,
	"gt":         func(v any, a []string, _ map[string]any) bool { return compareNum(v, a, ">") },
	"egt":        func(v any, a []string, _ map[string]any) bool { return compareNum(v, a, ">=") },
	"lt":         func(v any, a []string, _ map[string]any) bool { return compareNum(v, a, "<") },
	"elt":        func(v any, a []string, _ map[string]any) bool { return compareNum(v, a, "<=") },
	"regex":      ruleRegex,
	"json":       ruleJSON,
}

// defaultMessages 是默认提示语，可用 Message() 覆盖。
var defaultMessages = map[string]string{
	"require":    "{field}不能为空",
	"accepted":   "{field}必须接受",
	"number":     "{field}必须是数字",
	"integer":    "{field}必须是整数",
	"float":      "{field}必须是浮点数",
	"boolean":    "{field}必须是布尔值",
	"string":     "{field}必须是字符串",
	"array":      "{field}必须是数组",
	"email":      "{field}不是有效的邮箱",
	"url":        "{field}不是有效的链接",
	"ip":         "{field}不是有效的 IP",
	"mobile":     "{field}不是有效的手机号",
	"alpha":      "{field}只能是字母",
	"alphaNum":   "{field}只能是字母和数字",
	"alphaDash":  "{field}只能是字母、数字、下划线和破折号",
	"length":     "{field}长度不符合要求",
	"max":        "{field}不能超过 {arg}",
	"min":        "{field}不能小于 {arg}",
	"between":    "{field}必须在 {arg1} - {arg2} 之间",
	"in":         "{field}不在允许的取值内",
	"notIn":      "{field}使用了不允许的取值",
	"confirm":    "{field}两次输入不一致",
	"date":       "{field}不是有效日期",
	"dateFormat": "{field}日期格式不正确",
	"gt":         "{field}必须大于 {arg}",
	"egt":        "{field}必须大于或等于 {arg}",
	"lt":         "{field}必须小于 {arg}",
	"elt":        "{field}必须小于或等于 {arg}",
	"regex":      "{field}格式不正确",
	"json":       "{field}不是合法的 JSON",
}

var (
	reEmail     = regexp.MustCompile(`^[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}$`)
	reMobile    = regexp.MustCompile(`^1[3-9]\d{9}$`)
	reAlpha     = regexp.MustCompile(`^[a-zA-Z]+$`)
	reAlphaNum  = regexp.MustCompile(`^[a-zA-Z0-9]+$`)
	reAlphaDash = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
)

// ── 规则实现 ────────────────────────────────────────────────────────

func ruleRequire(v any, _ []string, _ map[string]any) bool {
	return !isEmpty(v)
}

func ruleAccepted(v any, _ []string, _ map[string]any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int:
		return x == 1
	case int64:
		return x == 1
	case float64:
		return x == 1
	case string:
		switch strings.ToLower(x) {
		case "1", "true", "on", "yes":
			return true
		}
	}
	return false
}

func ruleNumber(v any, _ []string, _ map[string]any) bool {
	_, ok := toFloat(v)
	return ok
}

func ruleInteger(v any, _ []string, _ map[string]any) bool {
	switch x := v.(type) {
	case int, int8, int16, int32, int64:
		return true
	case float64:
		return x == float64(int64(x))
	case string:
		_, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return err == nil
	}
	return false
}

func ruleFloat(v any, _ []string, _ map[string]any) bool {
	switch x := v.(type) {
	case float32, float64:
		return true
	case int, int8, int16, int32, int64:
		return true
	case string:
		_, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return err == nil
	}
	return false
}

func ruleBoolean(v any, _ []string, _ map[string]any) bool {
	switch x := v.(type) {
	case bool:
		return true
	case int, int64:
		return true
	case string:
		switch strings.ToLower(x) {
		case "0", "1", "true", "false":
			return true
		}
	}
	return false
}

func ruleString(v any, _ []string, _ map[string]any) bool {
	_, ok := v.(string)
	return ok
}

func ruleArray(v any, _ []string, _ map[string]any) bool {
	if v == nil {
		return false
	}
	k := reflect.ValueOf(v).Kind()
	return k == reflect.Slice || k == reflect.Array || k == reflect.Map
}

func ruleEmail(v any, _ []string, _ map[string]any) bool {
	return reEmail.MatchString(strOf(v))
}

func ruleURL(v any, _ []string, _ map[string]any) bool {
	u, err := url.Parse(strOf(v))
	return err == nil && u.Scheme != "" && u.Host != ""
}

func ruleIP(v any, _ []string, _ map[string]any) bool {
	return net.ParseIP(strOf(v)) != nil
}

func ruleMobile(v any, _ []string, _ map[string]any) bool {
	return reMobile.MatchString(strOf(v))
}

func ruleAlpha(v any, _ []string, _ map[string]any) bool { return reAlpha.MatchString(strOf(v)) }

func ruleAlphaNum(v any, _ []string, _ map[string]any) bool {
	return reAlphaNum.MatchString(strOf(v))
}

func ruleAlphaDash(v any, _ []string, _ map[string]any) bool {
	return reAlphaDash.MatchString(strOf(v))
}

// ruleLength 支持 length:5 与 length:2,10。
func ruleLength(v any, args []string, _ map[string]any) bool {
	n := sizeOf(v)
	if len(args) == 1 {
		want, err := strconv.Atoi(args[0])
		return err == nil && n == want
	}
	if len(args) >= 2 {
		lo, e1 := strconv.Atoi(args[0])
		hi, e2 := strconv.Atoi(args[1])
		return e1 == nil && e2 == nil && n >= lo && n <= hi
	}
	return false
}

// ruleMax 对数字比较数值，对字符串/切片比较长度。
func ruleMax(v any, args []string, _ map[string]any) bool {
	if len(args) == 0 {
		return false
	}
	if f, ok := toFloat(v); ok {
		limit, err := strconv.ParseFloat(args[0], 64)
		return err == nil && f <= limit
	}
	limit, err := strconv.Atoi(args[0])
	return err == nil && sizeOf(v) <= limit
}

// ruleMin 对数字比较数值，对字符串/切片比较长度。
func ruleMin(v any, args []string, _ map[string]any) bool {
	if len(args) == 0 {
		return false
	}
	if f, ok := toFloat(v); ok {
		limit, err := strconv.ParseFloat(args[0], 64)
		return err == nil && f >= limit
	}
	limit, err := strconv.Atoi(args[0])
	return err == nil && sizeOf(v) >= limit
}

func ruleBetween(v any, args []string, _ map[string]any) bool {
	if len(args) < 2 {
		return false
	}
	f, ok := toFloat(v)
	if !ok {
		return false
	}
	lo, e1 := strconv.ParseFloat(args[0], 64)
	hi, e2 := strconv.ParseFloat(args[1], 64)
	return e1 == nil && e2 == nil && f >= lo && f <= hi
}

func ruleIn(v any, args []string, _ map[string]any) bool {
	s := strOf(v)
	for _, a := range args {
		if s == a {
			return true
		}
	}
	return false
}

func ruleNotIn(v any, args []string, _ map[string]any) bool {
	return !ruleIn(v, args, nil)
}

func ruleConfirm(v any, args []string, data map[string]any) bool {
	if len(args) == 0 {
		return false
	}
	other, ok := data[args[0]]
	if !ok {
		return false
	}
	return strOf(v) == strOf(other)
}

func ruleDate(v any, _ []string, _ map[string]any) bool {
	_, err := time.ParseInLocation("2006-01-02", strOf(v), time.Local)
	return err == nil
}

func ruleDateFormat(v any, args []string, _ map[string]any) bool {
	if len(args) == 0 {
		return false
	}
	_, err := time.ParseInLocation(args[0], strOf(v), time.Local)
	return err == nil
}

func ruleRegex(v any, args []string, _ map[string]any) bool {
	if len(args) == 0 {
		return false
	}
	// 正则可能包含逗号，这里把参数重新拼回去
	pattern := strings.Join(args, ",")
	re, err := regexp.Compile(pattern)
	if err != nil {
		return false
	}
	return re.MatchString(strOf(v))
}

func ruleJSON(v any, _ []string, _ map[string]any) bool {
	return json.Valid([]byte(strOf(v)))
}

func compareNum(v any, args []string, op string) bool {
	if len(args) == 0 {
		return false
	}
	a, ok1 := toFloat(v)
	b, ok2 := toFloat(args[0])
	if !ok1 || !ok2 {
		return false
	}
	switch op {
	case ">":
		return a > b
	case ">=":
		return a >= b
	case "<":
		return a < b
	case "<=":
		return a <= b
	}
	return false
}

// ── 工具 ────────────────────────────────────────────────────────────

// isEmpty 判断值是否为空。0 与 false 不算空（与 TP 的 require 语义一致）。
func isEmpty(v any) bool {
	if v == nil {
		return true
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x) == ""
	case []byte:
		return len(x) == 0
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
		return rv.Len() == 0
	}
	return false
}

// sizeOf 返回长度：字符串按字符数，切片/映射按元素数。
func sizeOf(v any) int {
	switch x := v.(type) {
	case string:
		return utf8.RuneCountInString(x)
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
		return rv.Len()
	}
	return 0
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case int32:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	}
	return 0, false
}

func strOf(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	case nil:
		return ""
	default:
		return fmt.Sprint(x)
	}
}
