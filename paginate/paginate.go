// Package paginate 提供分页结果与 HTML 渲染（对应 ThinkPHP 的 paginate）。
//
//	page, err := orm.Of[User](conn).Where("status", 1).Paginate(c.InputInt("page", 1), 15)
//
//	page.WithContext(c.URL.Path, c.URL.Query())
//	return page                 // 输出 JSON（data + 分页元信息）
//	// 或 return page.HTML()    // 输出分页 HTML
package paginate

import (
	"fmt"
	"html/template"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// Link 是分页条上的一个条目。
type Link struct {
	Page     int
	Text     string
	URL      string
	Active   bool
	Disabled bool
	Gap      bool // 省略号
}

// Page 是分页结果。
type Page[T any] struct {
	Items   []T
	Total   int64
	Current int
	Size    int

	Path  string     // 当前请求路径
	Query url.Values // 当前查询串（会被复制）
	Param string     // 分页参数名，默认 page
}

// New 创建分页结果，自动纠正越界的分页参数。
func New[T any](items []T, total int64, current, size int) *Page[T] {
	if size <= 0 {
		size = 15
	}
	if current <= 0 {
		current = 1
	}
	return &Page[T]{Items: items, Total: total, Current: current, Size: size, Param: "page"}
}

// Total 页数，至少 1。
func (p *Page[T]) LastPage() int {
	if p.Size <= 0 {
		return 1
	}
	last := int((p.Total + int64(p.Size) - 1) / int64(p.Size))
	if last < 1 {
		return 1
	}
	return last
}

// Offset 返回当前页的偏移量（供查询使用）。
func (p *Page[T]) Offset() int {
	return (p.Current - 1) * p.Size
}

// HasPrev 是否有上一页。
func (p *Page[T]) HasPrev() bool { return p.Current > 1 }

// HasNext 是否有下一页。
func (p *Page[T]) HasNext() bool { return p.Current < p.LastPage() }

// ParamName 返回分页参数名。
func (p *Page[T]) ParamName() string {
	if p.Param == "" {
		return "page"
	}
	return p.Param
}

// WithContext 绑定请求上下文，之后才能生成正确的链接。
func (p *Page[T]) WithContext(path string, query url.Values) *Page[T] {
	p.Path = path
	p.Query = query
	return p
}

// URL 生成指定页的地址。第 1 页不携带分页参数，保持链接干净。
func (p *Page[T]) URL(page int) string {
	q := url.Values{}
	for k, vs := range p.Query {
		if k == p.ParamName() {
			continue
		}
		for _, v := range vs {
			q.Add(k, v)
		}
	}
	if page > 1 {
		q.Set(p.ParamName(), strconv.Itoa(page))
	}

	if len(q) == 0 {
		return p.Path
	}
	return p.Path + "?" + q.Encode()
}

// Links 生成分页条目：首尾页 + 当前页前后两页，中间用省略号。
//
// 候选页来自一个小集合（首尾页 + 当前页 ±2），排序后合并——
// 不从 1 遍历到 last：total 千万条、size=1 时那是一次百万次循环。
func (p *Page[T]) Links() []Link {
	last := p.LastPage()

	set := map[int]bool{1: true, last: true}
	for i := p.Current - 2; i <= p.Current+2; i++ {
		if i >= 1 && i <= last {
			set[i] = true
		}
	}

	pages := make([]int, 0, len(set))
	for i := range set {
		pages = append(pages, i)
	}
	sort.Ints(pages)

	links := make([]Link, 0, len(pages)+2)
	links = append(links, Link{
		Page:     p.Current - 1,
		Text:     "«",
		URL:      p.URL(p.Current - 1),
		Disabled: !p.HasPrev(),
	})

	prev := 0
	for _, n := range pages {
		if prev != 0 && n-prev > 1 {
			links = append(links, Link{Gap: true, Text: "..."})
		}
		links = append(links, Link{
			Page:   n,
			Text:   strconv.Itoa(n),
			URL:    p.URL(n),
			Active: n == p.Current,
		})
		prev = n
	}

	links = append(links, Link{
		Page:     p.Current + 1,
		Text:     "»",
		URL:      p.URL(p.Current + 1),
		Disabled: !p.HasNext(),
	})
	return links
}

// HTML 渲染分页条（与 ThinkPHP 的 Bootstrap 结构一致）。
//
// 返回 template.HTML 而不是 string：这是一个已构造好的可信 HTML 片段，
// 返回 string 会让模板里的 {$page.HTML} 被 html/template 二次转义，
// 页面直接显示成 &lt;ul&gt; 源码。类型标记表达了「这段不需要转义」的意图。
func (p *Page[T]) HTML() template.HTML {
	var b strings.Builder
	b.WriteString(`<ul class="pagination">`)

	for _, l := range p.Links() {
		switch {
		case l.Gap:
			b.WriteString(`<li class="disabled"><span>...</span></li>`)
		case l.Active:
			fmt.Fprintf(&b, `<li class="active"><span>%s</span></li>`, l.Text)
		case l.Disabled:
			fmt.Fprintf(&b, `<li class="disabled"><span>%s</span></li>`, l.Text)
		default:
			// URL 含请求 Path（WithContext 传入），必须转义后再进 href——
			// Path 里出现引号时（例如 %22 解码后）会截断属性注入事件处理器。
			fmt.Fprintf(&b, `<li><a href="%s">%s</a></li>`,
				template.HTMLEscapeString(l.URL), l.Text)
		}
	}

	b.WriteString(`</ul>`)
	return template.HTML(b.String())
}

// ToMap 返回适合 JSON 输出的结构。
func (p *Page[T]) ToMap() map[string]any {
	return map[string]any{
		"data":         p.Items,
		"total":        p.Total,
		"per_page":     p.Size,
		"current_page": p.Current,
		"last_page":    p.LastPage(),
	}
}

// Summary 返回「共 N 条」这类摘要文本。
func (p *Page[T]) Summary() string {
	return fmt.Sprintf("共 %d 条", p.Total)
}
