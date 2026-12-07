package lang_test

import (
	"fmt"
	"testing"

	"github.com/baibanser/risego-framework/lang"
)

const zhYAML = `
user:
  not_found: 用户不存在
  welcome: 你好，{name}
  count: 共 :n 条
order:
  paid: 已支付
`

const enYAML = `
user:
  not_found: User not found
  welcome: Hello, {name}
`

func newTranslator(t *testing.T) *lang.Translator {
	t.Helper()
	tr := lang.New().SetLocale("zh-cn")
	if err := tr.LoadYAML("zh-cn", []byte(zhYAML)); err != nil {
		t.Fatalf("加载中文包失败: %v", err)
	}
	if err := tr.LoadYAML("en", []byte(enYAML)); err != nil {
		t.Fatalf("加载英文包失败: %v", err)
	}
	return tr
}

func TestGetAndPlaceholders(t *testing.T) {
	tr := newTranslator(t)

	if got := tr.Get("user.not_found"); got != "用户不存在" {
		t.Fatalf("普通取文案错误: %q", got)
	}

	// {name} 风格
	if got := tr.Get("user.welcome", map[string]any{"name": "张三"}); got != "你好，张三" {
		t.Fatalf("花括号占位符错误: %q", got)
	}

	// :n 风格（Laravel 风格，迁移项目常用）
	if got := tr.Get("user.count", map[string]any{"n": 5}); got != "共 5 条" {
		t.Fatalf("冒号占位符错误: %q", got)
	}
}

// 找不到时返回 key 本身——空串在页面上完全看不出问题，key 能一眼发现。
func TestMissingReturnsKey(t *testing.T) {
	tr := newTranslator(t)
	if got := tr.Get("not.exist.key"); got != "not.exist.key" {
		t.Fatalf("缺失应返回 key，实际 %q", got)
	}
}

// 回退链：当前语言 → 回退语言 → key
func TestFallback(t *testing.T) {
	tr := newTranslator(t).SetFallback("zh-cn").SetLocale("en")

	// en 有
	if got := tr.Get("user.not_found"); got != "User not found" {
		t.Fatalf("英文包取值错误: %q", got)
	}
	// en 没有，回退到 zh-cn
	if got := tr.Get("order.paid"); got != "已支付" {
		t.Fatalf("回退语言未生效: %q", got)
	}
	// 都没有
	if got := tr.Get("nothing.here"); got != "nothing.here" {
		t.Fatalf("两级都缺失应返回 key: %q", got)
	}
}

// Clone 不能改动共享实例的语言，否则并发请求会串语言。
func TestCloneDoesNotMutate(t *testing.T) {
	tr := newTranslator(t)

	en := tr.Clone("en")
	if en.Locale() != "en" {
		t.Fatalf("Clone 语言错误: %q", en.Locale())
	}
	if tr.Locale() != "zh-cn" {
		t.Fatalf("Clone 污染了原实例: %q", tr.Locale())
	}
	if got := en.Get("user.not_found"); got != "User not found" {
		t.Fatalf("Clone 取值错误: %q", got)
	}
	// 共享语言包：Clone 后原实例不受影响，原实例仍能取到中文
	if got := tr.Get("user.not_found"); got != "用户不存在" {
		t.Fatalf("原实例取值被影响: %q", got)
	}
}

func TestNegotiate(t *testing.T) {
	tr := newTranslator(t)

	cases := []struct {
		header string
		want   string
	}{
		{"zh-CN,zh;q=0.9,en;q=0.8", "zh-cn"},
		{"en-US,en;q=0.9", "en"},
		{"en", "en"},
		// 只认已加载的语言；都没命中时保持当前语言
		{"fr-FR,fr;q=0.9", "zh-cn"},
		{"", "zh-cn"},
	}
	for _, tc := range cases {
		if got := tr.Negotiate(tc.header); got != tc.want {
			t.Fatalf("Negotiate(%q) = %q，期望 %q", tc.header, got, tc.want)
		}
	}
}

// 主语言匹配：请求 zh-CN 而只加载了 zh 时应命中 zh
func TestNegotiatePrimaryLanguage(t *testing.T) {
	tr := lang.New().SetLocale("en")
	if err := tr.LoadYAML("zh", []byte("a: 中文")); err != nil {
		t.Fatal(err)
	}
	if got := tr.Negotiate("zh-CN,zh;q=0.9"); got != "zh" {
		t.Fatalf("主语言匹配失败: %q", got)
	}
}

func TestHasAndLocales(t *testing.T) {
	tr := newTranslator(t)
	if !tr.Has("user.not_found") {
		t.Fatal("Has 应返回 true")
	}
	if tr.Has("nope") {
		t.Fatal("Has 对不存在的 key 应返回 false")
	}
	if got := tr.Locales(); len(got) != 2 || got[0] != "en" || got[1] != "zh-cn" {
		t.Fatalf("Locales 结果不符: %v", got)
	}
}

// ── T3 回归（审查 L1）────────────────────────────────────────────────

// L1 回归：Clone 与原实例共享 packs 与锁——并发地对克隆实例 Set、
// 对原实例 Get 不得产生数据竞态（-race 下本测试即护栏）。
func TestCloneSharedLockConcurrent(t *testing.T) {
	tr := lang.New()
	if err := tr.LoadYAML("zh-cn", []byte("user:\n  hi: 你好\n")); err != nil {
		t.Fatal(err)
	}
	clone := tr.Clone("zh-cn")

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			clone.Set("zh-cn", "user.dyn", fmt.Sprint(i))
		}
	}()
	for i := 0; i < 200; i++ {
		_ = tr.Get("user.hi")
	}
	<-done

	if got := clone.Get("user.dyn"); got == "" {
		t.Fatal("克隆实例应读到动态文案")
	}
}
