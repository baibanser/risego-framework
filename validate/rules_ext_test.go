package validate_test

import (
	"testing"

	"github.com/baibanser/risego-framework/validate"
)

// 中文相关规则：国内后台的姓名、地址、标签字段必用。
func TestChineseRules(t *testing.T) {
	cases := []struct {
		rule  string
		value any
		pass  bool
	}{
		{"chs", "张三", true},
		{"chs", "张三a", false},
		{"chs", "abc", false},
		{"chsAlpha", "张三abc", true},
		{"chsAlpha", "张三123", false},
		{"chsAlphaNum", "张三abc123", true},
		{"chsAlphaNum", "张三-1", false},
		{"chsDash", "张三_a-1", true},
		{"chsDash", "张三 a", false},
	}
	for _, tc := range cases {
		v := validate.New(validate.Rules{"x": tc.rule})
		err := v.Check(map[string]any{"x": tc.value})
		if tc.pass && err != nil {
			t.Fatalf("%s(%q) 应通过: %v", tc.rule, tc.value, err)
		}
		if !tc.pass && err == nil {
			t.Fatalf("%s(%q) 应失败", tc.rule, tc.value)
		}
	}
}

func TestDateRules(t *testing.T) {
	cases := []struct {
		rule  string
		value any
		pass  bool
	}{
		{"after:2026-01-01", "2026-06-01", true},
		{"after:2026-01-01", "2025-06-01", false},
		{"before:2026-12-31", "2026-06-01", true},
		{"before:2026-12-31", "2027-06-01", false},
		{"expire:2026-01-01,2026-12-31", "2026-06-01", true},
		{"expire:2026-01-01,2026-12-31", "2025-06-01", false},
		// 支持日期时间
		{"after:2026-01-01 00:00:00", "2026-01-01 10:00:00", true},
		// 支持 Unix 时间戳
		{"after:2026-01-01", int64(1800000000), true}, // 2027 年
	}
	for _, tc := range cases {
		v := validate.New(validate.Rules{"x": tc.rule})
		err := v.Check(map[string]any{"x": tc.value})
		if tc.pass && err != nil {
			t.Fatalf("%s(%v) 应通过: %v", tc.rule, tc.value, err)
		}
		if !tc.pass && err == nil {
			t.Fatalf("%s(%v) 应失败", tc.rule, tc.value)
		}
	}
}

func TestDifferentAndRequireIf(t *testing.T) {
	// different：两次输入必须不同
	v := validate.New(validate.Rules{"new": "different:old"})
	if err := v.Check(map[string]any{"new": "abc", "old": "abc"}); err == nil {
		t.Fatal("取值为同时不同规则应失败")
	}
	if err := v.Check(map[string]any{"new": "abc", "old": "xyz"}); err != nil {
		t.Fatalf("取值不同应通过: %v", err)
	}

	// requireIf：type=1 时 phone 必填
	rules := validate.Rules{"phone": "requireIf:type,1"}
	v = validate.New(rules)
	if err := v.Check(map[string]any{"type": "1", "phone": ""}); err == nil {
		t.Fatal("条件成立时空值应失败")
	}
	if err := v.Check(map[string]any{"type": "1", "phone": "13800138000"}); err != nil {
		t.Fatalf("条件成立且有值应通过: %v", err)
	}
	if err := v.Check(map[string]any{"type": "2", "phone": ""}); err != nil {
		t.Fatalf("条件不成立时不应强制: %v", err)
	}

	// requireWith：填了 password 时 confirm 必填
	v = validate.New(validate.Rules{"confirm": "requireWith:password"})
	if err := v.Check(map[string]any{"password": "x", "confirm": ""}); err == nil {
		t.Fatal("有 password 时 confirm 必填")
	}
	if err := v.Check(map[string]any{"password": "", "confirm": ""}); err != nil {
		t.Fatalf("无 password 时不应强制: %v", err)
	}
}

// 自定义规则可以通过 Extend 注册，不需要改框架代码。
func TestExtendCustomRule(t *testing.T) {
	validate.Extend("evenNumber", func(v any, _ []string, _ map[string]any) bool {
		n, ok := v.(int)
		return ok && n%2 == 0
	})
	validate.ExtendMessage("evenNumber", "{field}必须是偶数")

	v := validate.New(validate.Rules{"x": "evenNumber"})
	if err := v.Check(map[string]any{"x": 3}); err == nil {
		t.Fatal("奇数应失败")
	} else if err.Error() != "x必须是偶数" {
		t.Fatalf("自定义提示语未生效: %v", err)
	}
	if err := v.Check(map[string]any{"x": 4}); err != nil {
		t.Fatalf("偶数应通过: %v", err)
	}
}

// 未注入 DB 时 unique 必须明确报错，不能静默通过。
func TestUniqueWithoutDB(t *testing.T) {
	v := validate.New(validate.Rules{"email": "unique:user,email"})
	err := v.Check(map[string]any{"email": "a@b.com"})
	if err == nil {
		t.Fatal("未注入 DB 时 unique 应报错，而不是静默通过")
	}
	if !containsAny(err.Error(), "未注入数据库连接", "UseDB") {
		t.Fatalf("错误信息应说明原因: %v", err)
	}
}

// 上传文件规则：用最小结构体模拟 upload.File 的导出字段。
type fakeFile struct {
	Name string
	Size int64
}

func TestFileRules(t *testing.T) {
	cases := []struct {
		rule string
		file any
		pass bool
	}{
		{"file", &fakeFile{Name: "a.png", Size: 100}, true},
		{"file", "not-a-file", false},
		{"fileExt:jpg,png", &fakeFile{Name: "a.png"}, true},
		{"fileExt:jpg,png", &fakeFile{Name: "a.exe"}, false},
		{"fileMime:image/png", &fakeFile{Name: "a.png"}, true},
		{"fileMime:image/png", &fakeFile{Name: "a.jpg"}, false},
		{"fileSize:1", &fakeFile{Name: "a.png", Size: 500 * 1024}, true},
		{"fileSize:1", &fakeFile{Name: "a.png", Size: 2 * 1024 * 1024}, false},
	}
	for _, tc := range cases {
		v := validate.New(validate.Rules{"f": tc.rule})
		err := v.Check(map[string]any{"f": tc.file})
		if tc.pass && err != nil {
			t.Fatalf("%s 应通过: %v", tc.rule, err)
		}
		if !tc.pass && err == nil {
			t.Fatalf("%s 应失败（值 %+v）", tc.rule, tc.file)
		}
	}
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if len(s) >= len(sub) && indexOf(s, sub) >= 0 {
			return true
		}
	}
	return false
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
