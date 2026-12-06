package token

import (
	"regexp"
	"strings"
	"testing"
)

// TestGenerate 验证令牌的形状与随机性。
func TestGenerate(t *testing.T) {
	hexRe := regexp.MustCompile(`^[0-9a-f]{32}$`)

	tok := Generate()
	if !hexRe.MatchString(tok) {
		t.Fatalf("令牌应为 32 位 hex，实际 %q", tok)
	}

	seen := make(map[string]bool)
	for i := 0; i < 1000; i++ {
		s := Generate()
		if seen[s] {
			t.Fatalf("1000 次生成出现重复令牌 %q——熵源有问题", s)
		}
		seen[s] = true
	}
}

// TestEqual 验证比较语义：空值一律判负，比较是常量时间的。
func TestEqual(t *testing.T) {
	const tok = "0123456789abcdef0123456789abcdef"

	cases := []struct {
		expected, got string
		want          bool
	}{
		{tok, tok, true},
		{tok, tok + "x", false},
		{tok, "", false},
		{"", tok, false},
		{"", "", false}, // 双空不是「匹配」——没有基准值就无可信可言
		{"abc", tok, false},
	}
	for _, c := range cases {
		if got := Equal(c.expected, c.got); got != c.want {
			t.Fatalf("Equal(%q, %q) = %v，期望 %v", c.expected, c.got, got, c.want)
		}
	}
}

// TestFieldName 模板输出与验证读取必须用同一个名字。
func TestFieldName(t *testing.T) {
	if !strings.HasPrefix(FieldName, "__") || !strings.HasSuffix(FieldName, "__") {
		t.Fatalf("字段名应保持 TP 的 __xxx__ 形态，实际 %q", FieldName)
	}
}
