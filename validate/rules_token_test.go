package validate

import (
	"strings"
	"testing"
)

// TestRuleToken 验证 token 规则的判定语义。
func TestRuleToken(t *testing.T) {
	const expected = "0123456789abcdef0123456789abcdef"

	// 匹配
	v := New(Rules{"__token__": "token"}).UseToken(expected)
	if err := v.Check(map[string]any{"__token__": expected}); err != nil {
		t.Fatalf("正确令牌应通过: %v", err)
	}

	// 不匹配
	if err := v.Check(map[string]any{"__token__": strings.Repeat("f", 32)}); err == nil {
		t.Fatal("错误令牌应失败")
	}

	// 空值必须判负而不是跳过（keepsEmptyValue）
	if err := v.Check(map[string]any{"__token__": ""}); err == nil {
		t.Fatal("空令牌应失败，跳过等于没有防护")
	}
	if err := v.Check(map[string]any{}); err == nil {
		t.Fatal("缺字段应失败")
	}

	// 未注入期望值：明确报错而不是静默通过
	v2 := New(Rules{"__token__": "token"})
	err := v2.Check(map[string]any{"__token__": expected})
	if err == nil || !strings.Contains(err.Error(), "UseToken") {
		t.Fatalf("未注入期望令牌应明确报错，实际 %v", err)
	}

	// 值不是 string（表单解析可能给别的类型）：按字符串形式比较
	v3 := New(Rules{"__token__": "token"}).UseToken("123456")
	if err := v3.Check(map[string]any{"__token__": 123456}); err != nil {
		t.Fatalf("非 string 形态的相同令牌应通过: %v", err)
	}
}

// TestRuleTokenCheckAll CheckAll 路径同样要工作（批量表单场景）。
func TestRuleTokenCheckAll(t *testing.T) {
	const expected = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

	v := New(Rules{"__token__": "token", "name": "require"}).UseToken(expected)
	errs := v.CheckAll(map[string]any{"__token__": expected, "name": "张三"})
	if len(errs) != 0 {
		t.Fatalf("全部正确应无错误: %v", errs)
	}

	errs = v.CheckAll(map[string]any{"name": "张三"})
	if len(errs) != 1 || errs[0].Rule != "token" {
		t.Fatalf("缺令牌应报 token 错误: %v", errs)
	}
}
