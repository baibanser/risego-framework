package validate

import (
	"encoding/json"
	"fmt"
	"mime"
	"net"
	"net/url"
	"path/filepath"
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

	// 中文相关（国内后台的姓名、地址字段必用）
	"chs":         ruleCHS,
	"chsAlpha":    ruleCHSAlpha,
	"chsAlphaNum": ruleCHSAlphaNum,
	"chsDash":     ruleCHSDash,

	// 日期前后与过期
	"after":     ruleAfter,
	"before":    ruleBefore,
	"expire":    ruleExpire,
	"different": ruleDifferent,

	// 条件必填
	"requireIf":   ruleRequireIf,
	"requireWith": ruleRequireWith,

	// 文件上传
	"file":     ruleFile,
	"fileExt":  ruleFileExt,
	"fileMime": ruleFileMime,
	"fileSize": ruleFileSize,

	// 请求相关（value 由调用方传入，见各规则注释）
	"method":    ruleMethod,
	"activeUrl": ruleActiveURL,
	"allowIp":   ruleAllowIP,
	"denyIp":    ruleDenyIP,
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

	"chs":         "{field}只能是汉字",
	"chsAlpha":    "{field}只能是汉字、字母",
	"chsAlphaNum": "{field}只能是汉字、字母和数字",
	"chsDash":     "{field}只能是汉字、字母、数字和下划线破折号",

	"after":     "{field}必须在 {arg} 之后",
	"before":    "{field}必须在 {arg} 之前",
	"expire":    "{field}不在有效期范围内",
	"different": "{field}不能与 {arg} 相同",

	"requireIf":   "{field}不能为空",
	"requireWith": "{field}不能为空",

	"file":     "{field}必须是上传文件",
	"fileExt":  "{field}的扩展名不允许",
	"fileMime": "{field}的文件类型不允许",
	"fileSize": "{field}的文件大小超出限制",

	"method":    "{field}的请求方式必须是 {arg}",
	"activeUrl": "{field}不是可访问的有效域名",
	"allowIp":   "{field}不在允许的 IP 范围内",
	"denyIp":    "{field}在被禁止的 IP 范围内",

	"unique": "{field}已存在",

	"token": "{field}无效或已过期，请刷新页面重试",
}

var (
	reEmail     = regexp.MustCompile(`^[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}$`)
	reMobile    = regexp.MustCompile(`^1[3-9]\d{9}$`)
	reAlpha     = regexp.MustCompile(`^[a-zA-Z]+$`)
	reAlphaNum  = regexp.MustCompile(`^[a-zA-Z0-9]+$`)
	reAlphaDash = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
	reHostname  = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9-]*[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]*[a-zA-Z0-9])?)*$`)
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
	case uint, uint8, uint16, uint32, uint64:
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
	case uint, uint8, uint16, uint32, uint64:
		return true
	case string:
		_, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return err == nil
	}
	return false
}

// ruleBoolean 与 TP 一致只接受 true/false/0/1（'0'/'1'）。
// 任意非 0/1 整数（如 42）不是布尔值。
func ruleBoolean(v any, _ []string, _ map[string]any) bool {
	switch x := v.(type) {
	case bool:
		return true
	case int:
		return x == 0 || x == 1
	case int64:
		return x == 0 || x == 1
	case uint64:
		return x == 0 || x == 1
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
	case uint:
		return float64(x), true
	case uint8:
		return float64(x), true
	case uint16:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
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

// ── 中文相关 ──────────────────────────────────────────────────────────

var (
	reCHS         = regexp.MustCompile(`^[\p{Han}]+$`)
	reCHSAlpha    = regexp.MustCompile(`^[\p{Han}a-zA-Z]+$`)
	reCHSAlphaNum = regexp.MustCompile(`^[\p{Han}a-zA-Z0-9]+$`)
	reCHSDash     = regexp.MustCompile(`^[\p{Han}a-zA-Z0-9_\-]+$`)
)

func ruleCHS(v any, _ []string, _ map[string]any) bool {
	return reCHS.MatchString(strOf(v))
}

func ruleCHSAlpha(v any, _ []string, _ map[string]any) bool {
	return reCHSAlpha.MatchString(strOf(v))
}

func ruleCHSAlphaNum(v any, _ []string, _ map[string]any) bool {
	return reCHSAlphaNum.MatchString(strOf(v))
}

func ruleCHSDash(v any, _ []string, _ map[string]any) bool {
	return reCHSDash.MatchString(strOf(v))
}

// ── 日期 ──────────────────────────────────────────────────────────────

// ruleAfter 断言时间晚于参数时刻（"2026-01-01" 或 "now"）。
func ruleAfter(v any, args []string, _ map[string]any) bool {
	t, ok := parseAnyTime(v)
	if !ok {
		return false
	}
	ref, ok := parseRefTime(args)
	if !ok {
		return false
	}
	return t.After(ref)
}

// ruleBefore 断言时间早于参数时刻。
func ruleBefore(v any, args []string, _ map[string]any) bool {
	t, ok := parseAnyTime(v)
	if !ok {
		return false
	}
	ref, ok := parseRefTime(args)
	if !ok {
		return false
	}
	return t.Before(ref)
}

// ruleExpire 断言时间落在 [arg1, arg2] 区间内。
//
//	expire:2026-01-01,2026-12-31
func ruleExpire(v any, args []string, _ map[string]any) bool {
	if len(args) < 2 {
		return false
	}
	t, ok := parseAnyTime(v)
	if !ok {
		return false
	}
	from, ok1 := parseTimeString(args[0])
	to, ok2 := parseTimeString(args[1])
	if !ok1 || !ok2 {
		return false
	}
	return !t.Before(from) && !t.After(to)
}

// ruleDifferent 断言取值与另一字段不同（confirm 的反面）。
func ruleDifferent(v any, args []string, data map[string]any) bool {
	if len(args) < 1 {
		return false
	}
	other, exists := data[args[0]]
	if !exists {
		return false
	}
	return strOf(v) != strOf(other)
}

// parseRefTime 解析参照时间；支持 "now"。
func parseRefTime(args []string) (time.Time, bool) {
	if len(args) < 1 || args[0] == "" {
		return time.Time{}, false
	}
	if strings.EqualFold(args[0], "now") {
		return time.Now(), true
	}
	return parseTimeString(args[0])
}

// parseTimeString 支持日期、日期时间与 Unix 秒。
func parseTimeString(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02T15:04:05",
		"2006-01-02",
		"2006/01/02",
	} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, true
		}
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.Unix(n, 0), true
	}
	return time.Time{}, false
}

// parseAnyTime 把任意值转成时间（数字按 Unix 秒解释；JSON 解码出的
// 时间戳是 float64，同样支持）。
func parseAnyTime(v any) (time.Time, bool) {
	switch x := v.(type) {
	case time.Time:
		return x, true
	case string:
		return parseTimeString(x)
	case int64:
		return time.Unix(x, 0), true
	case int:
		return time.Unix(int64(x), 0), true
	case uint64:
		return time.Unix(int64(x), 0), true
	case float64:
		return time.Unix(int64(x), 0), true
	}
	return time.Time{}, false
}

// ── 条件必填 ──────────────────────────────────────────────────────────

// ruleRequireIf 当另一字段等于指定值时本字段必填。
//
//	requireIf:type,1
func ruleRequireIf(v any, args []string, data map[string]any) bool {
	if len(args) < 2 {
		return false
	}
	other, exists := data[args[0]]
	if !exists || strOf(other) != args[1] {
		// 条件不成立时不强制
		return true
	}
	return !isEmpty(v)
}

// ruleRequireWith 当另一字段有值时本字段必填。
//
//	requireWith:password
func ruleRequireWith(v any, args []string, data map[string]any) bool {
	if len(args) < 1 {
		return false
	}
	other, exists := data[args[0]]
	if !exists || isEmpty(other) {
		return true
	}
	return !isEmpty(v)
}

// ── 文件上传 ──────────────────────────────────────────────────────────
//
// 文件值约定为 *upload.File。validate 不直接 import http/upload（那会形成
// 「验证器依赖 HTTP 层」的方向），改用反射按字段名取值：
// Name / Size 是 upload.File 的导出字段，MIME 则按扩展名推断。
//
// 用反射的代价可忽略（只在上传校验时走一次），换来的是 validate 包
// 保持对 HTTP 层零依赖——它也能被 CLI、消息队列等场景复用。

func asFileFields(v any) (name string, size int64, ok bool) {
	if v == nil {
		return "", 0, false
	}
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Ptr {
		if rv.IsNil() {
			return "", 0, false
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return "", 0, false
	}

	nameField := rv.FieldByName("Name")
	sizeField := rv.FieldByName("Size")
	if !nameField.IsValid() || !sizeField.IsValid() {
		return "", 0, false
	}
	if nameField.Kind() != reflect.String || sizeField.Kind() != reflect.Int64 {
		return "", 0, false
	}
	return nameField.String(), sizeField.Int(), true
}

func ruleFile(v any, _ []string, _ map[string]any) bool {
	_, _, ok := asFileFields(v)
	return ok
}

// ruleFileExt 扩展名白名单：fileExt:jpg,png,gif
func ruleFileExt(v any, args []string, _ map[string]any) bool {
	name, _, ok := asFileFields(v)
	if !ok || len(args) == 0 {
		return false
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	for _, a := range args {
		if strings.ToLower(strings.TrimSpace(a)) == ext {
			return true
		}
	}
	return false
}

// ruleFileMime MIME 白名单：fileMime:image/png,image/jpeg
//
// MIME 由扩展名推断（http.DetectContentType 需要读文件内容，
// 验证阶段不宜为此把文件读一遍）。
func ruleFileMime(v any, args []string, _ map[string]any) bool {
	name, _, ok := asFileFields(v)
	if !ok || len(args) == 0 {
		return false
	}
	mime := strings.ToLower(mimeByExt(filepath.Ext(name)))
	for _, a := range args {
		if strings.ToLower(strings.TrimSpace(a)) == mime {
			return true
		}
	}
	return false
}

// ruleFileSize 大小上限，单位 MB（与 TP 一致）：fileSize:2
func ruleFileSize(v any, args []string, _ map[string]any) bool {
	_, size, ok := asFileFields(v)
	if !ok || len(args) == 0 {
		return false
	}
	limit, err := strconv.ParseFloat(strings.TrimSpace(args[0]), 64)
	if err != nil {
		return false
	}
	return float64(size) <= limit*1024*1024
}

// mimeByExt 用常见扩展名映射 MIME。
func mimeByExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	case ".pdf":
		return "application/pdf"
	case ".zip":
		return "application/zip"
	case ".txt":
		return "text/plain"
	case ".csv":
		return "text/csv"
	}
	return mime.TypeByExtension(strings.ToLower(ext))
}

// ── 请求相关规则 ────────────────────────────────────────────────────
//
// 与 TP 的差异：TP 的 method / allowIp / denyIp 校验的是「当前请求对象」，
// 数据校验轨道里没有请求——语义改为校验字段值本身。典型用法是把
// 请求方法或客户端 IP 放进待校验字段（如网关透传的 X-Forwarded-For）。

// ruleMethod HTTP 方法白名单（大小写不敏感）：method:GET,POST
//
//	"method": data["_method"]   // 表单伪装请求方式
func ruleMethod(v any, args []string, _ map[string]any) bool {
	m := strings.ToUpper(strOf(v))
	if m == "" || len(args) == 0 {
		return false
	}
	for _, a := range args {
		if strings.ToUpper(strings.TrimSpace(a)) == m {
			return true
		}
	}
	return false
}

// ruleActiveUrl 域名必须能解析出 IP（DNS A/AAAA 记录）：activeUrl
//
// 值可以是裸域名，也可以是完整 URL（自动提取 host）。会发起真实 DNS
// 查询，注意在内网/离线环境会校验失败——这正是 TP 的语义。
// 主机名先过语法预校验再查 DNS：语法非法直接失败，不消耗网络请求。
func ruleActiveURL(v any, _ []string, _ map[string]any) bool {
	s := strOf(v)
	if s == "" {
		return false
	}
	host := s
	if u, err := url.Parse(s); err == nil && u.Host != "" {
		host = u.Hostname()
	}
	host = strings.TrimSuffix(strings.TrimSpace(host), ".")
	if !reHostname.MatchString(host) {
		return false
	}
	addrs, err := net.LookupHost(host)
	return err == nil && len(addrs) > 0
}

// ipInList 判断 IP 是否命中 CIDR 网段或单个 IP 列表。
func ipInList(ipStr string, args []string) bool {
	ip := net.ParseIP(strings.TrimSpace(ipStr))
	if ip == nil {
		return false
	}
	for _, a := range args {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		if strings.Contains(a, "/") {
			if _, n, err := net.ParseCIDR(a); err == nil && n.Contains(ip) {
				return true
			}
			continue
		}
		if p := net.ParseIP(a); p != nil && p.Equal(ip) {
			return true
		}
	}
	return false
}

// ruleAllowIP IP 白名单：allowIp:10.0.0.0/8,127.0.0.1
func ruleAllowIP(v any, args []string, _ map[string]any) bool {
	return ipInList(strOf(v), args)
}

// ruleDenyIP IP 黑名单：IP 不落在任何被禁网段内才通过。
// 值不是合法 IP 时直接不通过（无法证明不在黑名单里）。
func ruleDenyIP(v any, args []string, _ map[string]any) bool {
	if net.ParseIP(strings.TrimSpace(strOf(v))) == nil {
		return false
	}
	return !ipInList(strOf(v), args)
}
