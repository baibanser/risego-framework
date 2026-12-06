// Package model 是示例博客的数据模型。
//
// 迁移对照：
//
//	class Post extends Model { protected $table = 'post'; }
//	→ type Post struct { orm.Base; ... }
//
// 表名按类型名 snake_case 推断（Post → post），与 TP 的约定一致。
package model

import (
	"time"

	"github.com/baibanser/risego-framework/orm"
)

// Post 文章。
//
// CreatedAt / UpdatedAt 是字段名约定，不需要额外声明就会自动填充。
// 嵌入 orm.SoftDeletes 后，查询自动带 deleted_at IS NULL，Delete 变为软删除。
type Post struct {
	orm.Base
	orm.SoftDeletes

	ID        int64     `db:"id" pk:"true"`
	Title     string    `db:"title"`
	Body      string    `db:"body"`
	Status    int       `db:"status"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

// Comments 一对多：post.id ← comment.post_id。
//
// 迁移对照：
//
//	public function comments() { return $this->hasMany('Comment', 'post_id', 'id'); }
//	→ func (p *Post) Comments() *orm.HasMany[Comment]
//
// 关联名 "comments" 必须显式写：Go 拿不到"调用时的方法名"。
func (p *Post) Comments() *orm.HasMany[Comment] {
	return orm.HasManyOf[Comment](p, "comments", "post_id", "id")
}

// GetStatusTextAttr 获取器：只在 Attr() / ToMap() 时生效。
//
// 迁移对照：protected function getStatusTextAttr($value, $data) { ... }
//
// 两处必须知道的约定：
//  1. 直接读 p.Status 不触发获取器，必须 p.Attr("status_text") 或 p.ToMap()。
//  2. status_text 没有对应列，所以入参 v 是 nil——需要读其他字段时，
//     从接收者 p 上读（PK 的 $data 在这里对应「方法接收者」）。
func (p *Post) GetStatusTextAttr(any) any {
	if p.Status == 1 {
		return "已发布"
	}
	return "草稿"
}

// Excerpt 返回摘要（自定义业务方法，不属于框架约定）。
func (p *Post) Excerpt() string {
	r := []rune(p.Body)
	if len(r) <= 60 {
		return p.Body
	}
	return string(r[:60]) + "…"
}

// Comment 评论。
type Comment struct {
	orm.Base

	ID        int64     `db:"id" pk:"true"`
	PostID    int64     `db:"post_id"`
	Author    string    `db:"author"`
	Body      string    `db:"body"`
	CreatedAt time.Time `db:"created_at"`
}

// Post 从属关联：comment.post_id → post.id。
//
// 迁移对照：public function post() { return $this->belongsTo('Post', 'post_id', 'id'); }
func (c *Comment) Post() *orm.BelongsTo[Post] {
	return orm.BelongsToOf[Post](c, "post", "post_id", "id")
}
