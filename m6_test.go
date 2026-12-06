package rise_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/paginate"
	"github.com/baibanser/risego-framework/risetest"
	"github.com/baibanser/risego-framework/view/thinktpl"
)

// 控制器返回模板渲染结果，直接输出 HTML。
func TestViewThroughHTTP(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "index"), 0o755); err != nil {
		t.Fatal(err)
	}
	tpl := `<h1>{$title}</h1><ul>{volist name="list" id="vo"}<li>{$i}.{$vo}</li>{/volist}</ul>`
	if err := os.WriteFile(filepath.Join(dir, "index", "index.html"), []byte(tpl), 0o644); err != nil {
		t.Fatal(err)
	}

	a := risetest.New(t)
	a.Config().Set("view.dir", dir)

	a.Get("/", func(c *rise.Context) (any, error) {
		return c.View("index/index", map[string]any{
			"title": "首页",
			"list":  []string{"甲", "乙"},
		})
	})

	w := a.Client().Get("/")
	a.Client().AssertStatus(w, 200)

	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("应为 HTML 响应，实际 %s", ct)
	}

	body := w.Body.String()
	for _, want := range []string{"<h1>首页</h1>", "<li>1.甲</li>", "<li>2.乙</li>"} {
		if !strings.Contains(body, want) {
			t.Fatalf("输出缺少 %q:\n%s", want, body)
		}
	}
}

// 模板里的变量仍然会被转义，模板标签本身不转义。
func TestViewEscapesData(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.html"), []byte(`{$v}`), 0o644); err != nil {
		t.Fatal(err)
	}

	a := risetest.New(t)
	a.Config().Set("view.dir", dir)
	a.Get("/", func(c *rise.Context) (any, error) {
		return c.View("x", map[string]any{"v": `<script>bad()</script>`})
	})

	body := a.Client().Get("/").Body.String()
	if strings.Contains(body, "<script>") {
		t.Fatalf("模板变量未转义: %s", body)
	}
}

// 模板不存在时应返回错误，而不是空白页。
func TestViewMissingTemplate(t *testing.T) {
	a := risetest.New(t)
	a.Config().Set("view.dir", t.TempDir())

	a.Get("/", func(c *rise.Context) (any, error) {
		return c.View("nope", nil)
	})

	w := a.Client().Get("/")
	if w.Code == 200 {
		t.Fatalf("缺模板应报错，实际 %d", w.Code)
	}
}

// WithTemplateTagLibs：Boot 选项注册的自定义标签库对所有模板生效。
func TestViewWithTagLibOption(t *testing.T) {
	dir := t.TempDir()
	viewDir := filepath.Join(dir, "view")
	if err := os.MkdirAll(viewDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(viewDir, "x.html"), []byte(`{badge text="$v"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	writeConfig(t, dir, `
app:
  name: demo
  env: local
  debug: true
`)

	app := rise.New()
	if err := app.Boot(rise.WithBasePath(dir), rise.WithTemplateTagLibs(testBadgeLib{})); err != nil {
		t.Fatalf("Boot 失败: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	out, err := app.View().String("x", map[string]any{"v": "接线成功"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `<span class="badge">接线成功</span>`) {
		t.Fatalf("自定义标签未生效: %s", out)
	}
}

// testBadgeLib 最小标签库：一个自闭合标签。
type testBadgeLib struct{}

func (testBadgeLib) Name() string { return "test" }

func (testBadgeLib) Tags() map[string]thinktpl.Tag {
	return map[string]thinktpl.Tag{
		"badge": {
			Attrs: []string{"text"},
			Handler: func(r *thinktpl.Runner, attrs map[string]string, _ string) (string, error) {
				return `<span class="badge">{{` + r.VarExpr(attrs["text"]) + `}}</span>`, nil
			},
		},
	}
}

// 模板 + 分页：控制器把分页结果塞进数据，模板渲染分页条。
func TestViewWithPaginator(t *testing.T) {
	dir := t.TempDir()
	tpl := `{$page.HTML}`
	if err := os.WriteFile(filepath.Join(dir, "p.html"), []byte(tpl), 0o644); err != nil {
		t.Fatal(err)
	}

	a := risetest.New(t)
	a.Config().Set("view.dir", dir)

	a.Get("/list", func(c *rise.Context) (any, error) {
		page := paginate.New([]string{"a"}, 100, 2, 10).
			WithContext(c.URL.Path, c.URL.Query())
		return c.View("p", map[string]any{"page": page})
	})

	body := a.Client().Get("/list").Body.String()
	// 必须断言未转义的真实标签：只看 "pagination" 子串的话，
	// 被转义成 &lt;ul class=&#34;pagination&#34;&gt; 也能通过。
	if !strings.Contains(body, `<ul class="pagination">`) {
		t.Fatalf("分页条被转义或未渲染: %s", body)
	}
}

var _ = http.MethodGet
