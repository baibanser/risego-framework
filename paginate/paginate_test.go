package paginate_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/paginate"
)

func TestPageMath(t *testing.T) {
	p := paginate.New([]int{1, 2, 3}, 100, 3, 10)

	if p.LastPage() != 10 {
		t.Fatalf("LastPage want 10 got %d", p.LastPage())
	}
	if p.Offset() != 20 {
		t.Fatalf("Offset want 20 got %d", p.Offset())
	}
	if !p.HasPrev() || !p.HasNext() {
		t.Fatal("中间页应同时有上/下一页")
	}

	// 越界参数自动纠正
	p2 := paginate.New([]int{}, 0, -5, 0)
	if p2.Current != 1 || p2.Size != 15 {
		t.Fatalf("默认值未生效: current=%d size=%d", p2.Current, p2.Size)
	}
	if p2.LastPage() != 1 {
		t.Fatalf("空结果也应有 1 页，实际 %d", p2.LastPage())
	}
}

func TestURLKeepsOtherQuery(t *testing.T) {
	p := paginate.New([]int{}, 50, 1, 10).
		WithContext("/user", url.Values{"keyword": []string{"张"}, "page": []string{"1"}})

	// 第 1 页不带 page 参数
	if got := p.URL(1); got != "/user?keyword=%E5%BC%A0" {
		t.Fatalf("第 1 页 URL 不符: %s", got)
	}
	// 第 2 页带 page，且保留其他参数
	if got := p.URL(2); !strings.Contains(got, "page=2") || !strings.Contains(got, "keyword=") {
		t.Fatalf("第 2 页 URL 不符: %s", got)
	}
	// 没有其他参数时不产生 ?
	p2 := paginate.New([]int{}, 50, 1, 10).WithContext("/user", nil)
	if got := p2.URL(3); got != "/user?page=3" {
		t.Fatalf("URL 不符: %s", got)
	}
}

func TestLinksWindow(t *testing.T) {
	// 共 20 页，当前第 10 页：首尾 + 8..12
	p := paginate.New([]int{}, 200, 10, 10).WithContext("/x", nil)
	links := p.Links()

	var texts []string
	for _, l := range links {
		texts = append(texts, l.Text)
	}
	joined := strings.Join(texts, ",")

	if !strings.Contains(joined, "1") || !strings.Contains(joined, "20") {
		t.Fatalf("应包含首尾页: %s", joined)
	}
	if !strings.Contains(joined, "...") {
		t.Fatalf("中间应有省略号: %s", joined)
	}
	if len(links) > 11 {
		t.Fatalf("条目过多，窗口未生效: %d", len(links))
	}
}

func TestHTMLEscaping(t *testing.T) {
	p := paginate.New([]int{}, 30, 2, 10).
		WithContext("/user", url.Values{"q": []string{"a&b"}})

	html := string(p.HTML())
	if !strings.HasPrefix(html, `<ul class="pagination">`) {
		t.Fatalf("HTML 结构不符: %s", html)
	}
	if !strings.Contains(html, `<li class="active"><span>2</span></li>`) {
		t.Fatalf("当前页未高亮: %s", html)
	}
	if !strings.Contains(html, `>«</a>`) {
		t.Fatalf("上一页链接缺失: %s", html)
	}

	// 第一页：上一页应禁用
	first := paginate.New([]int{}, 30, 1, 10).WithContext("/user", nil)
	if !strings.Contains(string(first.HTML()), `<li class="disabled"><span>«</span></li>`) {
		t.Fatalf("第一页的上一页应禁用: %s", first.HTML())
	}
	// 最后一页：下一页应禁用
	last := paginate.New([]int{}, 30, 3, 10).WithContext("/user", nil)
	if !strings.Contains(string(last.HTML()), `<li class="disabled"><span>»</span></li>`) {
		t.Fatalf("最后一页的下一页应禁用: %s", last.HTML())
	}
	// 参数已转义，不能出现裸 &
	if strings.Contains(html, "q=a&b") {
		t.Fatalf("URL 未转义: %s", html)
	}
}

func TestToMap(t *testing.T) {
	p := paginate.New([]string{"a", "b"}, 42, 3, 5)
	m := p.ToMap()

	if m["total"] != int64(42) || m["per_page"] != 5 || m["current_page"] != 3 {
		t.Fatalf("ToMap 字段不符: %#v", m)
	}
	if m["last_page"] != 9 {
		t.Fatalf("last_page want 9 got %v", m["last_page"])
	}
	if items, ok := m["data"].([]string); !ok || len(items) != 2 {
		t.Fatalf("data 不符: %#v", m["data"])
	}
}

// T6-R2 回归：URL 含 Path（WithContext 传入），必须转义后再进 href。
// 修复前 `?x=` 之外的引号会截断 href 属性，注入事件处理器。
func TestHTMLPathEscaped(t *testing.T) {
	p := paginate.New([]int{1, 2, 3}, 30, 2, 15)
	p.WithContext(`/list"onmouseover="alert(1)`, nil)
	html := string(p.HTML())
	if strings.Contains(html, `"onmouseover`) {
		t.Fatalf("Path 未转义直接进 href: %s", html)
	}
	if !strings.Contains(html, `href="/list&#34;onmouseover=`) {
		t.Fatalf("href 应包含转义后的 Path: %s", html)
	}
}
