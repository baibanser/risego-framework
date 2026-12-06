// Package controller 是示例博客的控制器。
//
// 迁移对照：
//
//	class Post extends Controller {
//	    public function index() { return $this->fetch(); }
//	}
//	→ type Post struct{}; func (c *Post) Index(ctx *rise.Context) (any, error)
//
// 三处形态变化：
//  1. 不继承 Controller，普通结构体即可。
//  2. $this->request → ctx 参数。
//  3. $this->fetch/assign → 一次 ctx.View(name, map)。
package controller

import (
	"strconv"
	"time"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/cache"
	"github.com/baibanser/risego-framework/orm"
	"github.com/baibanser/risego-framework/validate"

	"github.com/baibanser/risego-framework/examples/blog/app/blog/model"
)

const (
	pageSize   = 5
	totalKey   = "blog:total"
	totalCache = time.Minute
)

// Post 只放依赖，不放请求状态——它是单实例，所有请求共享。
type Post struct{}

// NewPost 构造控制器。Boot 时调用一次。
func NewPost() *Post { return &Post{} }

// Index 列表页：搜索 + 分页 + 缓存文章总数。
func (c *Post) Index(ctx *rise.Context) (any, error) {
	conn, err := ctx.DB()
	if err != nil {
		return nil, rise.Abort(503, "数据库不可用: "+err.Error())
	}

	kw := ctx.Query("kw")
	cur := ctx.InputInt("page", 1)

	m := orm.Of[model.Post](conn).WithContext(ctx.Context())
	if kw != "" {
		// 迁移对照：where('title', 'like', "%$kw%")
		m = m.Where("title", "like", "%"+kw+"%")
	}

	page, err := m.Order("id desc").Paginate(cur, pageSize)
	if err != nil {
		return nil, err
	}
	// 让分页链接带上当前路径与其他查询参数（保留 kw）
	page.WithContext(ctx.URL.Path, ctx.URL.Query())

	// 模板拿到的是 map 而不是模型：获取器与 hidden/append 才会生效。
	// 直接用模型的话，{$vo.status_text} 取不到东西（Go 无法拦截字段访问）。
	list := make([]map[string]any, 0, len(page.Items))
	for _, p := range page.Items {
		p.Hidden("deleted_at")
		list = append(list, p.ToMap())
	}

	total, err := c.siteTotal(ctx)
	if err != nil {
		return nil, err
	}

	return ctx.View("post/index", map[string]any{
		"title": "文章列表",
		"list":  list,
		"page":  page,
		"kw":    kw,
		"total": total,
	})
}

// Show 详情页：预载评论。
//
// 迁移对照：$post->comments（惰性加载，N+1）→ With("comments")（一次 IN）
func (c *Post) Show(ctx *rise.Context) (any, error) {
	id := ctx.InputInt("id")
	if id <= 0 {
		return nil, rise.Abort(404, "文章不存在")
	}

	conn, err := ctx.DB()
	if err != nil {
		return nil, rise.Abort(503, "数据库不可用: "+err.Error())
	}

	// Find 未命中返回 (nil, nil)，不是 error——对应 TP 的 find() 返回 null。
	p, err := orm.Of[model.Post](conn).WithContext(ctx.Context()).With("comments").Where("id", id).Find()
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, rise.Abort(404, "文章不存在")
	}

	data := p.Hidden("deleted_at", "updated_at").ToMap()
	data["excerpt"] = p.Excerpt()

	if v, ok := p.Relation("comments"); ok {
		if cs, ok := v.([]*model.Comment); ok {
			out := make([]map[string]any, 0, len(cs))
			for _, cm := range cs {
				out = append(out, cm.ToMap())
			}
			data["comments"] = out
		}
	}
	data["title"] = p.Title

	return ctx.View("post/show", data)
}

// New 新建表单。
func (c *Post) New(ctx *rise.Context) (any, error) {
	return ctx.View("post/new", map[string]any{"title": "写文章"})
}

// Create 保存文章：绑定 → 校验 → 入库 → 清缓存 → 跳转。
func (c *Post) Create(ctx *rise.Context) (any, error) {
	// 迁移对照：$request->param() 批量绑定到结构体，比 TP 更严格（类型转换失败会报错）
	var req struct {
		Title string `form:"title"`
		Body  string `form:"body"`
	}
	if err := ctx.Bind(&req); err != nil {
		return nil, rise.Abort(422, err.Error())
	}

	// 迁移对照：$validate = new Validate([...]); $validate->check($data)
	// Scene 用于固定校验顺序：Rules 是 map，默认顺序由字段名字典序决定。
	v := validate.New(map[string]any{
		"title": "require|max:100",
		"body":  "require|min:10",
	}).Label("title", "标题").Label("body", "正文").
		Scene("create", "title", "body")

	if err := v.Check(ctx.All(), "create"); err != nil {
		return nil, rise.Abort(422, err.Error())
	}

	conn, err := ctx.DB()
	if err != nil {
		return nil, rise.Abort(503, "数据库不可用: "+err.Error())
	}

	p := &model.Post{Title: req.Title, Body: req.Body, Status: 1}
	// 时间戳由框架按字段名自动填充；主键通过 RETURNING 回填。
	if err := orm.Of[model.Post](conn).WithContext(ctx.Context()).Create(p); err != nil {
		return nil, err
	}

	// 数据变了，缓存必须失效——否则用户会看到"发布了但列表没变"。
	_ = ctx.Cache().Delete(ctx.Context(), totalKey)

	return ctx.Redirect("/post/" + strconv.FormatInt(p.ID, 10)), nil
}

// Delete 删除文章（软删除）。
func (c *Post) Delete(ctx *rise.Context) (any, error) {
	id := ctx.InputInt("id")
	if id <= 0 {
		return nil, rise.Abort(404, "文章不存在")
	}

	conn, err := ctx.DB()
	if err != nil {
		return nil, rise.Abort(503, "数据库不可用: "+err.Error())
	}

	p, err := orm.Of[model.Post](conn).WithContext(ctx.Context()).Where("id", id).Find()
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, rise.Abort(404, "文章不存在")
	}

	// 嵌入 SoftDeletes，所以这里是写 deleted_at 而不是物理删除。
	if err := p.Delete(); err != nil {
		return nil, err
	}

	_ = ctx.Cache().Delete(ctx.Context(), totalKey)
	return ctx.Redirect("/"), nil
}

// siteTotal 返回文章总数，缓存 60 秒。
//
// 这里演示缓存的一个关键限制：基础类型（int64）能原样还原，
// 结构体取回会变成 map[string]any。所以缓存里放标量最安全。
func (c *Post) siteTotal(ctx *rise.Context) (int64, error) {
	v, err := cache.Remember(ctx.Context(), totalKey, totalCache, func() (any, error) {
		conn, err := ctx.DB()
		if err != nil {
			return nil, err
		}
		return orm.Of[model.Post](conn).WithContext(ctx.Context()).Count()
	})
	if err != nil {
		return 0, err
	}

	if n, ok := v.(int64); ok {
		return n, nil
	}
	return 0, nil
}
