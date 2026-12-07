package validate_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/validate"
)

func TestBasicRules(t *testing.T) {
	v := validate.New(map[string]any{
		"name":  "require|max:5",
		"age":   "require|integer|between:1,120",
		"email": "require|email",
	})

	ok := map[string]any{"name": "张三", "age": "18", "email": "a@b.com"}
	if err := v.Check(ok); err != nil {
		t.Fatalf("应通过: %v", err)
	}

	cases := []struct {
		name  string
		data  map[string]any
		field string
		rule  string
	}{
		{"缺少必填", map[string]any{"age": 18, "email": "a@b.com"}, "name", "require"},
		{"超长", map[string]any{"name": "abcdef", "age": 18, "email": "a@b.com"}, "name", "max"},
		{"非整数", map[string]any{"name": "a", "age": "x", "email": "a@b.com"}, "age", "integer"},
		{"超出范围", map[string]any{"name": "a", "age": 200, "email": "a@b.com"}, "age", "between"},
		{"邮箱非法", map[string]any{"name": "a", "age": 18, "email": "bad"}, "email", "email"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := v.Check(c.data)
			if err == nil {
				t.Fatal("应校验失败")
			}
			ve, ok := err.(*validate.ValidationError)
			if !ok {
				t.Fatalf("错误类型不符: %T", err)
			}
			if ve.Field != c.field || ve.Rule != c.rule {
				t.Fatalf("want %s/%s got %s/%s", c.field, c.rule, ve.Field, ve.Rule)
			}
		})
	}
}

// 非 require 规则在值为空时应跳过（与 TP 一致）。
func TestEmptySkipsOtherRules(t *testing.T) {
	v := validate.New(map[string]any{
		"nickname": "max:5",
		"age":      "integer",
	})

	if err := v.Check(map[string]any{}); err != nil {
		t.Fatalf("空值应跳过非 require 规则: %v", err)
	}
	if err := v.Check(map[string]any{"nickname": ""}); err != nil {
		t.Fatalf("空字符串也应跳过: %v", err)
	}
}

func TestMaxMinLengthVsNumber(t *testing.T) {
	v := validate.New(map[string]any{
		"title": "max:3",
		"score": "max:100",
	})

	// 字符串按字符数
	if err := v.Check(map[string]any{"title": "abcdef", "score": 50}); err == nil {
		t.Fatal("字符串超长应失败")
	}
	// 数字按数值
	if err := v.Check(map[string]any{"title": "ab", "score": 101}); err == nil {
		t.Fatal("数字超大应失败")
	}
	// 中文按字符数，不按字节
	if err := v.Check(map[string]any{"title": "中文三", "score": 1}); err != nil {
		t.Fatalf("中文三字符不应超限: %v", err)
	}
}

func TestConfirmInRegex(t *testing.T) {
	v := validate.New(map[string]any{
		"password": "require|min:6|confirm:password_confirm",
		"code":     []string{"require", `regex:^[A-Z]+\|[0-9]+$`},
	})

	if err := v.Check(map[string]any{
		"password": "123456", "password_confirm": "123456", "code": "AB|12",
	}); err != nil {
		t.Fatalf("应通过: %v", err)
	}

	if err := v.Check(map[string]any{
		"password": "123456", "password_confirm": "654321", "code": "AB|12",
	}); err == nil {
		t.Fatal("两次密码不一致应失败")
	}

	// 正则里的 | 不应被当成规则分隔符
	if err := v.Check(map[string]any{
		"password": "123456", "password_confirm": "123456", "code": "ab12",
	}); err == nil {
		t.Fatal("正则应不匹配")
	}
}

func TestScene(t *testing.T) {
	v := validate.New(map[string]any{
		"name":     "require",
		"email":    "require|email",
		"password": "min:6",
	}).Scene("create", "name", "email")

	// 场景只校验指定字段
	if err := v.Check(map[string]any{"name": "a", "email": "a@b.com"}, "create"); err != nil {
		t.Fatalf("场景校验应通过: %v", err)
	}
	if err := v.Check(map[string]any{"name": "a"}, "create"); err == nil {
		t.Fatal("场景内缺 email 应失败")
	}

	// 不指定场景时校验全部
	if err := v.Check(map[string]any{"name": "a", "email": "a@b.com"}); err != nil {
		t.Fatalf("全量校验应通过: %v", err)
	}
}

func TestCustomMessageAndLabel(t *testing.T) {
	v := validate.New(map[string]any{"name": "require|max:3"}).
		Label("name", "用户名").
		Message("name.require", "请填写用户名")

	err := v.Check(map[string]any{})
	if err == nil || err.Error() != "请填写用户名" {
		t.Fatalf("自定义消息未生效: %v", err)
	}

	// 默认消息应使用 label 与参数
	err = v.Check(map[string]any{"name": "abcd"})
	if err == nil || !strings.Contains(err.Error(), "用户名") || !strings.Contains(err.Error(), "3") {
		t.Fatalf("默认消息占位符未替换: %v", err)
	}
}

func TestMiscRules(t *testing.T) {
	v := validate.New(map[string]any{
		"url":    "url",
		"ip":     "ip",
		"mobile": "mobile",
		"date":   "date",
		"meta":   "json",
		"status": "in:1,2,3",
		"slug":   "alphaDash",
	})

	good := map[string]any{
		"url": "https://example.com/x", "ip": "127.0.0.1", "mobile": "13800138000",
		"date": "2026-12-06", "meta": `{"a":1}`, "status": 2, "slug": "a-b_c",
	}
	if err := v.Check(good); err != nil {
		t.Fatalf("应通过: %v", err)
	}

	bad := map[string]any{
		"url": "not a url", "ip": "999.1.1.1", "mobile": "12345",
		"date": "2026/12/06", "meta": "{bad", "status": 9, "slug": "a b",
	}
	if err := v.Check(bad); err == nil {
		t.Fatal("非法值应失败")
	}
}

func TestCheckAllReturnsMultiple(t *testing.T) {
	v := validate.New(map[string]any{
		"a": "require",
		"b": "require",
	})

	errs := v.CheckAll(map[string]any{})
	if len(errs) != 2 {
		t.Fatalf("期望 2 条错误，实际 %d", len(errs))
	}
}

func TestUnknownRule(t *testing.T) {
	v := validate.New(map[string]any{"a": "noSuchRule"})
	err := v.Check(map[string]any{"a": "x"})
	if err == nil || !strings.Contains(err.Error(), "unknown rule") {
		t.Fatalf("未知规则应报错: %v", err)
	}
}

// ── T8 回归：规则配置错误必须显式报错，不静默吞 ─────────────────────

// TYPE-1 回归：[]any 形式的规则（JSON 配置加载的常见类型）此前被
// 静默吞掉——整个字段的校验失效且无任何提示。
func TestRuleTypeAnySupported(t *testing.T) {
	v := validate.New(map[string]any{"name": []any{"require", "max:25"}})

	// 空值命中 require
	if err := v.Check(map[string]any{"name": ""}); err == nil {
		t.Fatal("[]any 规则应正常生效（require 应判负）")
	}

	// 合法值通过
	if err := v.Check(map[string]any{"name": "张三"}); err != nil {
		t.Fatalf("[]any 规则合法值应通过: %v", err)
	}

	// []any 里混入非 string 项：显式报错
	v2 := validate.New(map[string]any{"age": []any{"require", 25}})
	if err := v2.Check(map[string]any{"age": 30}); err == nil || !strings.Contains(err.Error(), "应为字符串") {
		t.Fatalf("[]any 混入非字符串应报错: %v", err)
	}

	// 完全不支持的类型：显式报错
	v3 := validate.New(map[string]any{"age": 123})
	if err := v3.Check(map[string]any{"age": 30}); err == nil || !strings.Contains(err.Error(), "无法解析") {
		t.Fatalf("不支持类型应报错: %v", err)
	}
}

// UINT-1 回归：uint 系来源（cache 解码产物）此前过 integer 判负、
// boolean 对任意整数放行（42 也算布尔）。
func TestUintSourcesAndBooleanStrictness(t *testing.T) {
	v := validate.New(map[string]any{"age": "require|integer"})
	if err := v.Check(map[string]any{"age": uint64(42)}); err != nil {
		t.Fatalf("uint64 合法整数应通过: %v", err)
	}

	v2 := validate.New(map[string]any{"flag": "boolean"})
	if err := v2.Check(map[string]any{"flag": 42}); err == nil {
		t.Fatal("boolean 规则对 42 应判负（TP 语义只收 0/1/true/false）")
	}
	if err := v2.Check(map[string]any{"flag": 1}); err != nil {
		t.Fatalf("boolean 规则对 1 应通过: %v", err)
	}
	if err := v2.Check(map[string]any{"flag": "true"}); err != nil {
		t.Fatalf("boolean 规则对 \"true\" 应通过: %v", err)
	}
}

// SCENE-1 回归：场景名拼错此前静默回落全字段校验。
func TestUnknownSceneFailsFast(t *testing.T) {
	v := validate.New(map[string]any{"name": "require"}).Scene("create", "name")

	err := v.Check(map[string]any{}, "creat")
	if err == nil || !strings.Contains(err.Error(), "未注册") {
		t.Fatalf("未注册场景应显式报错: %v", err)
	}

	errs := v.CheckAll(map[string]any{}, "creat")
	if len(errs) != 1 || !strings.Contains(errs[0].Message, "未注册") {
		t.Fatalf("CheckAll 未注册场景应返回一条配置错误: %#v", errs)
	}

	// 正常场景不受影响
	if err := v.Check(map[string]any{"name": ""}, "create"); err == nil {
		t.Fatal("已注册场景应正常校验")
	}
}
