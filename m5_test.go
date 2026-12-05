package rise_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/paginate"
	"github.com/baibanser/risego-framework/risetest"
	"github.com/baibanser/risego-framework/validate"
)

// 走完整链路：表单 → 校验 → 绑定 → 返回 JSON。
func TestFormValidateBindFlow(t *testing.T) {
	a := risetest.New(t)

	type createReq struct {
		Name  string `form:"name"`
		Email string `form:"email"`
	}

	rules := validate.New(map[string]any{
		"name":  "require|max:20",
		"email": "require|email",
	}).Label("name", "用户名").Label("email", "邮箱")

	a.Post("/user", func(c *rise.Context) (any, error) {
		if err := rules.Check(c.All()); err != nil {
			return nil, rise.Abort(http.StatusUnprocessableEntity, err.Error())
		}
		var req createReq
		if err := c.Bind(&req); err != nil {
			return nil, rise.Abort(http.StatusBadRequest, err.Error())
		}
		return map[string]any{"name": req.Name, "email": req.Email}, nil
	})

	// 缺少必填 → 422，提示语带字段别名（AJAX 请求拿 JSON，避免调试页干扰断言）
	bad := a.Client().RequestWith(http.MethodPost, "/user", map[string]string{
		"X-Requested-With": "XMLHttpRequest",
	})
	a.Client().AssertStatus(bad, 422)
	if !strings.Contains(bad.Body.String(), "不能为空") {
		t.Fatalf("校验提示不符: %s", bad.Body.String())
	}

	// Rules 是 map，字段校验顺序被字典序决定（email 先于 name）。
	// 需要固定优先级时用 Scene 显式列出顺序。
	ordered := validate.New(map[string]any{
		"name":  "require",
		"email": "require",
	}).Label("name", "用户名").Scene("create", "name", "email")
	if err := ordered.Check(map[string]any{}, "create"); err == nil || !strings.Contains(err.Error(), "用户名") {
		t.Fatalf("场景顺序未生效: %v", err)
	}

	// 正常提交 → 200
	form := url.Values{"name": {"张三"}, "email": {"a@b.com"}}
	ok := a.Client().Request(http.MethodPost, "/user", strings.NewReader(form.Encode()))
	a.Client().AssertStatus(ok, 200)
	if !strings.Contains(ok.Body.String(), "张三") {
		t.Fatalf("绑定结果不符: %s", ok.Body.String())
	}
}

// 分页结果既能输出 JSON，也能渲染 HTML。
func TestPaginateOutput(t *testing.T) {
	a := risetest.New(t)

	items := []string{"a", "b", "c"}
	a.Get("/list", func(c *rise.Context) (any, error) {
		page := paginate.New(items, 100, c.InputInt("page", 1), 10).
			WithContext(c.URL.Path, c.URL.Query())

		if c.Query("format") == "html" {
			return page.HTML(), nil
		}
		return page.ToMap(), nil
	})

	// JSON 形式
	var body struct {
		Data        []string `json:"data"`
		Total       int64    `json:"total"`
		CurrentPage int      `json:"current_page"`
		LastPage    int      `json:"last_page"`
	}
	a.Client().JSON("/list?page=2", &body)
	if body.Total != 100 || body.CurrentPage != 2 || body.LastPage != 10 || len(body.Data) != 3 {
		t.Fatalf("分页 JSON 不符: %+v", body)
	}

	// HTML 形式
	w := a.Client().Get("/list?page=2&format=html")
	if !strings.Contains(w.Body.String(), `<ul class="pagination">`) {
		t.Fatalf("分页 HTML 不符: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `page=3`) {
		t.Fatalf("下一页链接缺失: %s", w.Body.String())
	}
	// 当前页不能被渲染成链接
	if strings.Contains(w.Body.String(), `<a href="?page=2">2</a>`) {
		t.Fatal("当前页不应是链接")
	}
}
