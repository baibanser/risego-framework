// Package lang 提供多语言文案（对应 ThinkPHP 的 Lang）。
//
// 语言包是「扁平的点语法 key → 文案」映射，落盘形态是 YAML：
//
//	lang/zh-cn.yaml
//	  user:
//	    not_found: 用户不存在
//	    welcome: 你好，{name}
//	  order:
//	    paid: 已支付
//
// 用法：
//
//	lang.Load("zh-cn", "lang/zh-cn.yaml")
//	lang.Get("user.welcome", map[string]any{"name": "张三"})  // 你好，张三
//
// 与 ThinkPHP 的差异：TP 用 `{:lang('user.welcome')}` 之类的模板标签，
// 这里直接用模板函数（`{:lang('user.welcome')}` 已经能工作，因为
// 未知函数会走模板函数表），不需要额外的标签。
package lang

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"gopkg.in/yaml.v3"
)

// Translator 是一个语言包集合：语言名 → 扁平 key → 文案。
type Translator struct {
	// mu 保护 packs。用指针是为了 Clone：克隆实例与原实例共享
	// 同一份 packs，必须共享同一把锁——各持一把锁去读写同一张
	// map 是数据竞态（审查 T3-L1）。
	mu       *sync.RWMutex
	locale   string // 当前语言（如 "zh-cn"）
	fallback string // 找不到时回退的语言
	packs    map[string]map[string]string
}

// New 创建空的翻译器。
func New() *Translator {
	return &Translator{
		mu:       &sync.RWMutex{},
		locale:   "zh-cn",
		fallback: "zh-cn",
		packs:    map[string]map[string]string{},
	}
}

// SetLocale 设置当前语言。语言名会被转成小写。
func (t *Translator) SetLocale(locale string) *Translator {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.locale = normalize(locale)
	return t
}

// Locale 返回当前语言。
func (t *Translator) Locale() string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.locale
}

// SetFallback 设置回退语言。
func (t *Translator) SetFallback(locale string) *Translator {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.fallback = normalize(locale)
	return t
}

// LoadFile 从 YAML 文件加载一个语言包。
//
// 同一个语言多次加载会合并（后加载的覆盖同名 key），
// 这样可以把公共文案与模块文案拆到不同文件。
func (t *Translator) LoadFile(locale, path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("lang: read %s: %w", path, err)
	}
	return t.LoadYAML(locale, raw)
}

// LoadDir 加载目录下所有 YAML 文件（按文件名排序）。
//
// 文件名约定 `{locale}.yaml` 或 `{locale}_{scope}.yaml`，
// 例如 `zh-cn.yaml`、`zh-cn_validate.yaml`。
func (t *Translator) LoadDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("lang: read dir %s: %w", dir, err)
	}

	var names []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext == ".yaml" || ext == ".yml" {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	for _, name := range names {
		locale := normalize(strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)))
		// 去掉 _scope 后缀
		if i := strings.Index(locale, "_"); i > 0 {
			locale = locale[:i]
		}
		if err := t.LoadFile(locale, filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

// LoadYAML 从内存里的 YAML 内容加载。
func (t *Translator) LoadYAML(locale string, raw []byte) error {
	var tree any
	if err := yaml.Unmarshal(raw, &tree); err != nil {
		return fmt.Errorf("lang: parse yaml: %w", err)
	}

	flat := map[string]string{}
	flatten("", tree, flat)

	locale = normalize(locale)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.packs[locale] == nil {
		t.packs[locale] = map[string]string{}
	}
	for k, v := range flat {
		t.packs[locale][k] = v
	}
	return nil
}

// Set 直接设置一条文案（测试与动态文案用）。
func (t *Translator) Set(locale, key, value string) *Translator {
	locale = normalize(locale)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.packs[locale] == nil {
		t.packs[locale] = map[string]string{}
	}
	t.packs[locale][key] = value
	return t
}

// Get 取文案并替换占位符。
//
//	t.Get("user.welcome", map[string]any{"name": "张三"})
//
// 占位符支持 `{name}` 与 `:name` 两种写法（后者是 Laravel 风格，
// 迁移项目里两种都用得上）。
//
// 找不到时按「当前语言 → 回退语言 → 原 key」三级降级：
// 返回 key 本身而不是空串，是因为空串在页面上完全看不出问题，
// 而显示 key 能让人立刻发现缺翻译。
func (t *Translator) Get(key string, vars ...map[string]any) string {
	t.mu.RLock()
	locale := t.locale
	fallback := t.fallback
	msg, ok := t.packs[locale][key]
	if !ok && fallback != locale {
		msg, ok = t.packs[fallback][key]
	}
	t.mu.RUnlock()

	if !ok {
		return key
	}
	if len(vars) > 0 && vars[0] != nil {
		msg = replaceVars(msg, vars[0])
	}
	return msg
}

// Has 判断某条 key 是否存在于当前语言（或回退语言）。
func (t *Translator) Has(key string) bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if _, ok := t.packs[t.locale][key]; ok {
		return true
	}
	if t.fallback != t.locale {
		_, ok := t.packs[t.fallback][key]
		return ok
	}
	return false
}

// Clone 返回一个共享语言包、但语言不同的视图。
//
// 用途：按请求的 Accept-Language 切语言时不污染共享实例。
// 语言包与锁都共享：克隆实例上再 Set/LoadYAML 也是安全的
// （与原实例互斥地写同一张 map），克隆之间只差 locale/fallback。
func (t *Translator) Clone(locale string) *Translator {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return &Translator{
		mu:       t.mu,
		locale:   normalize(locale),
		fallback: t.fallback,
		packs:    t.packs,
	}
}

// Locales 返回已加载的语言列表（排序后）。
func (t *Translator) Locales() []string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]string, 0, len(t.packs))
	for l := range t.packs {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

// Negotiate 按 Accept-Language 头挑一个已加载的语言。
//
//	Negotiate("zh-CN,zh;q=0.9,en;q=0.8") → "zh-cn"
//
// 规则：按 q 值降序尝试，第一个有语言包的就用它；
// 都没命中时返回当前语言（即不变更）。没有可用语言包时不做任何假设——
// 盲目切成一个不存在的语言只会让所有文案变成 key。
func (t *Translator) Negotiate(acceptLanguage string) string {
	candidates := parseAcceptLanguage(acceptLanguage)

	t.mu.RLock()
	defer t.mu.RUnlock()

	for _, c := range candidates {
		// 1. 精确匹配（zh-cn）
		if _, ok := t.packs[c]; ok {
			return c
		}
		// 2. 主语言匹配（zh-cn → zh）
		if i := strings.Index(c, "-"); i > 0 {
			primary := c[:i]
			if _, ok := t.packs[primary]; ok {
				return primary
			}
		}
	}
	return t.locale
}

// parseAcceptLanguage 解析 Accept-Language，按 q 值降序返回语言名。
func parseAcceptLanguage(header string) []string {
	type item struct {
		lang string
		q    float64
	}
	var items []item

	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		lang := part
		q := 1.0
		if i := strings.Index(part, ";"); i > 0 {
			lang = strings.TrimSpace(part[:i])
			rest := part[i+1:]
			if j := strings.Index(rest, "q="); j >= 0 {
				if v, err := strconv.ParseFloat(strings.TrimSpace(rest[j+2:]), 64); err == nil {
					q = v
				}
			}
		}
		if lang == "*" {
			continue
		}
		items = append(items, item{lang: normalize(lang), q: q})
	}

	sort.SliceStable(items, func(i, j int) bool { return items[i].q > items[j].q })

	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.lang
	}
	return out
}

// flatten 把嵌套 map 摊平成点语法 key。
func flatten(prefix string, node any, out map[string]string) {
	switch v := node.(type) {
	case map[string]any:
		for k, sub := range v {
			key := k
			if prefix != "" {
				key = prefix + "." + k
			}
			flatten(key, sub, out)
		}
	case map[any]any:
		for k, sub := range v {
			key := fmt.Sprint(k)
			if prefix != "" {
				key = prefix + "." + key
			}
			flatten(key, sub, out)
		}
	default:
		if prefix != "" {
			out[prefix] = fmt.Sprint(v)
		}
	}
}

// replaceVars 替换 {name} 与 :name 两种占位符。
//
// 已知限制（审查 T3-L2 登记，不改）：:name 是裸子串替换，
// 变量名存在前缀包含关系时可能误伤——如同时传 {n: "x", name: "y"}
// 且文案含 ":name"，":n" 先替换会把文案破坏成 "xame"。
// 规避方式：避免用互为前缀的变量名；{name} 形式无此问题。
func replaceVars(msg string, vars map[string]any) string {
	for k, v := range vars {
		s := fmt.Sprint(v)
		msg = strings.ReplaceAll(msg, "{"+k+"}", s)
		msg = strings.ReplaceAll(msg, ":"+k, s)
	}
	return msg
}

// normalize 统一语言名：小写、下划线转连字符（zh_CN → zh-cn）。
func normalize(locale string) string {
	locale = strings.ToLower(strings.TrimSpace(locale))
	return strings.ReplaceAll(locale, "_", "-")
}

// ── 默认实例（对应 TP 的 Lang 门面）────────────────────────────────────

var current atomic.Pointer[Translator]

// SetDefault 设置包级函数使用的翻译器。
func SetDefault(t *Translator) { current.Store(t) }

// Default 返回默认翻译器（未初始化时创建空实例）。
func Default() *Translator {
	if t := current.Load(); t != nil {
		return t
	}
	t := New()
	current.CompareAndSwap(nil, t)
	return current.Load()
}

// Get 用默认翻译器取文案。
func Get(key string, vars ...map[string]any) string { return Default().Get(key, vars...) }

// SetLocale 设置默认翻译器的语言。
func SetLocale(locale string) { Default().SetLocale(locale) }

// Locale 返回默认翻译器的当前语言。
func Locale() string { return Default().Locale() }
