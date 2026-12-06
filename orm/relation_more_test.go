package orm_test

import (
	"context"
	"testing"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/db/pgx"
	"github.com/baibanser/risego-framework/internal/testdb"
	"github.com/baibanser/risego-framework/orm"
)

// ── 模型 ────────────────────────────────────────────────────────────

type R2User struct {
	orm.Base
	ID   int64  `db:"id" pk:"true"`
	Name string `db:"name"`
}

func (u *R2User) Roles() *orm.BelongsToMany[R2Role] {
	return orm.BelongsToManyOf[R2Role](u, "roles", "r2_user_role", "user_id", "role_id")
}

func (u *R2User) Posts() *orm.HasMany[R2Post] {
	return orm.HasManyOf[R2Post](u, "posts", "user_id", "id")
}

// Comments 走 user → post → comment 的通过关联。
func (u *R2User) Comments() *orm.HasManyThrough[R2Comment] {
	return orm.HasManyThroughOf[R2Comment](u, "comments", "r2_post", "user_id", "post_id")
}

type R2Role struct {
	orm.Base
	ID   int64  `db:"id" pk:"true"`
	Name string `db:"name"`
}

type R2Post struct {
	orm.Base
	ID     int64  `db:"id" pk:"true"`
	UserID int64  `db:"user_id"`
	Title  string `db:"title"`
}

func (p *R2Post) Comments() *orm.HasMany[R2Comment] {
	return orm.HasManyOf[R2Comment](p, "comments", "post_id", "id")
}

func (p *R2Post) Notes() *orm.MorphMany[R2Note] {
	return orm.MorphManyOf[R2Note](p, "notes", "commentable")
}

type R2Comment struct {
	orm.Base
	ID     int64  `db:"id" pk:"true"`
	PostID int64  `db:"post_id"`
	Body   string `db:"body"`
}

type R2Note struct {
	orm.Base
	ID              int64  `db:"id" pk:"true"`
	CommentableID   int64  `db:"commentable_id"`
	CommentableType string `db:"commentable_type"`
	Body            string `db:"body"`
}

// ── 建表 ────────────────────────────────────────────────────────────

func setupMore(t *testing.T, conn *pgx.Conn) {
	t.Helper()
	ctx := context.Background()

	tables := []string{"r2_note", "r2_comment", "r2_user_role", "r2_post", "r2_role", "r2_user"}
	for _, tb := range tables {
		_, _ = conn.Exec(ctx, `DROP TABLE IF EXISTS "`+tb+`"`)
	}

	stmts := []string{
		`CREATE TABLE "r2_user" ("id" bigserial PRIMARY KEY, "name" text NOT NULL DEFAULT '')`,
		`CREATE TABLE "r2_role" ("id" bigserial PRIMARY KEY, "name" text NOT NULL DEFAULT '')`,
		`CREATE TABLE "r2_user_role" ("user_id" bigint NOT NULL, "role_id" bigint NOT NULL)`,
		`CREATE TABLE "r2_post" (
			"id" bigserial PRIMARY KEY,
			"user_id" bigint NOT NULL,
			"title" text NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE "r2_comment" (
			"id" bigserial PRIMARY KEY,
			"post_id" bigint NOT NULL,
			"body" text NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE "r2_note" (
			"id" bigserial PRIMARY KEY,
			"commentable_id" bigint NOT NULL,
			"commentable_type" text NOT NULL DEFAULT '',
			"body" text NOT NULL DEFAULT ''
		)`,
	}
	for _, stmt := range stmts {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}

	t.Cleanup(func() {
		for _, tb := range tables {
			_, _ = conn.Exec(context.Background(), `DROP TABLE IF EXISTS "`+tb+`"`)
		}
	})
}

// seedMore 建 2 个用户、3 个角色、3 篇帖子、4 条评论、2 条笔记。
func seedMore(t *testing.T, conn *pgx.Conn) (users []*R2User, posts []*R2Post) {
	t.Helper()
	ctx := context.Background()

	um := orm.Of[R2User](conn)
	rm := orm.Of[R2Role](conn)
	pm := orm.Of[R2Post](conn)
	cm := orm.Of[R2Comment](conn)
	nm := orm.Of[R2Note](conn)

	for _, n := range []string{"alice", "bob"} {
		u := &R2User{Name: n}
		if err := um.Create(u); err != nil {
			t.Fatal(err)
		}
		users = append(users, u)
	}

	var roles []*R2Role
	for _, n := range []string{"admin", "editor", "viewer"} {
		r := &R2Role{Name: n}
		if err := rm.Create(r); err != nil {
			t.Fatal(err)
		}
		roles = append(roles, r)
	}

	// alice: admin + editor；bob: viewer
	pivot := [][2]int64{
		{users[0].ID, roles[0].ID},
		{users[0].ID, roles[1].ID},
		{users[1].ID, roles[2].ID},
	}
	for _, p := range pivot {
		if _, err := conn.Exec(ctx,
			`INSERT INTO "r2_user_role" ("user_id","role_id") VALUES ($1,$2)`, p[0], p[1]); err != nil {
			t.Fatal(err)
		}
	}

	// alice 2 篇，bob 1 篇
	for _, p := range []*R2Post{
		{UserID: users[0].ID, Title: "a1"},
		{UserID: users[0].ID, Title: "a2"},
		{UserID: users[1].ID, Title: "b1"},
	} {
		if err := pm.Create(p); err != nil {
			t.Fatal(err)
		}
		posts = append(posts, p)
	}

	// 前两篇各 2 条评论，第三篇 0 条
	for i := range 2 {
		for range 2 {
			if err := cm.Create(&R2Comment{PostID: posts[i].ID, Body: "c"}); err != nil {
				t.Fatal(err)
			}
		}
	}

	// 第一条帖子 2 条笔记；再来一条属于其他类型的笔记，不应被查到
	for range 2 {
		if err := nm.Create(&R2Note{
			CommentableID: posts[0].ID, CommentableType: "r2_post", Body: "n",
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := nm.Create(&R2Note{
		CommentableID: posts[0].ID, CommentableType: "something_else", Body: "x",
	}); err != nil {
		t.Fatal(err)
	}

	return users, posts
}

// ── 用例 ────────────────────────────────────────────────────────────

func TestBelongsToMany(t *testing.T) {
	conn := testdb.Open(t)
	setupMore(t, conn)
	users, _ := seedMore(t, conn)

	u, err := orm.Of[R2User](conn).Where("id", users[0].ID).Find()
	if err != nil {
		t.Fatal(err)
	}

	roles, err := u.Roles().Get()
	if err != nil {
		t.Fatal(err)
	}
	if len(roles) != 2 {
		t.Fatalf("alice 应有 2 个角色，实际 %d", len(roles))
	}

	// 预载：3 次查询（用户 + 中间表 + 角色表）
	counting := &countingConn{Conn: conn}
	list, err := orm.Of[R2User](counting).With("roles").Order("id asc").Select()
	if err != nil {
		t.Fatal(err)
	}
	if counting.queries != 3 {
		t.Fatalf("多对多预载应查 3 次，实际 %d", counting.queries)
	}

	for i, u := range list {
		v, ok := u.Relation("roles")
		if !ok {
			t.Fatalf("用户 %d 未预载 roles", i)
		}
		got := v.([]*R2Role)
		want := 2
		if i == 1 {
			want = 1
		}
		if len(got) != want {
			t.Fatalf("用户 %d 应有 %d 个角色，实际 %d", i, want, len(got))
		}
	}
}

func TestHasManyThrough(t *testing.T) {
	conn := testdb.Open(t)
	setupMore(t, conn)
	users, _ := seedMore(t, conn)

	u, _ := orm.Of[R2User](conn).Where("id", users[0].ID).Find()
	comments, err := u.Comments().Get()
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 4 {
		t.Fatalf("alice 的两篇帖子共有 4 条评论，实际 %d", len(comments))
	}

	// bob 只有 1 篇帖子且没有评论
	bob, _ := orm.Of[R2User](conn).Where("id", users[1].ID).Find()
	none, err := bob.Comments().Get()
	if err != nil {
		t.Fatal(err)
	}
	if len(none) != 0 {
		t.Fatalf("bob 不应有评论，实际 %d", len(none))
	}
}

func TestMorphMany(t *testing.T) {
	conn := testdb.Open(t)
	setupMore(t, conn)
	posts := seedMorePosts(t, conn)

	p, _ := orm.Of[R2Post](conn).Where("id", posts[0].ID).Find()
	notes, err := p.Notes().Get()
	if err != nil {
		t.Fatal(err)
	}

	// 只应拿到 commentable_type = r2_post 的两条
	if len(notes) != 2 {
		t.Fatalf("应只取到本类型的 2 条笔记，实际 %d", len(notes))
	}
	for _, n := range notes {
		if n.CommentableType != "r2_post" {
			t.Fatalf("拿到了其他类型的记录: %+v", n)
		}
	}
}

// seedMorePosts 只播种并返回帖子（供多态用例使用）。
func seedMorePosts(t *testing.T, conn *pgx.Conn) []*R2Post {
	t.Helper()
	_, posts := seedMore(t, conn)
	return posts
}

// 嵌套预载：users → posts → comments，三次查询。
func TestNestedWith(t *testing.T) {
	conn := testdb.Open(t)
	setupMore(t, conn)
	seedMore(t, conn)

	counting := &countingConn{Conn: conn}
	users, err := orm.Of[R2User](counting).With("posts.comments").Order("id asc").Select()
	if err != nil {
		t.Fatal(err)
	}

	if counting.queries != 3 {
		t.Fatalf("嵌套预载应查 3 次，实际 %d", counting.queries)
	}

	// alice 的第一篇帖子应有 2 条评论
	v, ok := users[0].Relation("posts")
	if !ok {
		t.Fatal("未预载 posts")
	}
	posts := v.([]*R2Post)
	if len(posts) != 2 {
		t.Fatalf("alice 应有 2 篇帖子，实际 %d", len(posts))
	}

	vc, ok := posts[0].Relation("comments")
	if !ok {
		t.Fatal("嵌套层未预载 comments")
	}
	if got := len(vc.([]*R2Comment)); got != 2 {
		t.Fatalf("第一篇帖子应有 2 条评论，实际 %d", got)
	}

	// 第二篇帖子也应有（同一批数据）
	vc2, _ := posts[1].Relation("comments")
	if got := len(vc2.([]*R2Comment)); got != 2 {
		t.Fatalf("第二篇帖子应有 2 条评论，实际 %d", got)
	}
}

// WithCount：一次分组查询拿到所有父对象的条数。
func TestWithCount(t *testing.T) {
	conn := testdb.Open(t)
	setupMore(t, conn)
	seedMore(t, conn)

	users, err := orm.Of[R2User](conn).WithCount("posts").Order("id asc").Select()
	if err != nil {
		t.Fatal(err)
	}

	if got := users[0].RelationCount("posts"); got != 2 {
		t.Fatalf("alice 应有 2 篇帖子，实际 %d", got)
	}
	if got := users[1].RelationCount("posts"); got != 1 {
		t.Fatalf("bob 应有 1 篇帖子，实际 %d", got)
	}

	// ToMap 输出 posts_count
	m := users[0].ToMap()
	if m["posts_count"] != int64(2) {
		t.Fatalf("ToMap 未输出计数: %#v", m["posts_count"])
	}

	// 多对多也能计数
	users2, err := orm.Of[R2User](conn).WithCount("roles").Order("id asc").Select()
	if err != nil {
		t.Fatal(err)
	}
	if got := users2[0].RelationCount("roles"); got != 2 {
		t.Fatalf("alice 应有 2 个角色，实际 %d", got)
	}
}

// 关联名写错要报错（含嵌套层）。
//
// 嵌套层的校验发生在预载时：需要先有父数据，才能知道下一层的模型类型。
func TestUnknownRelationNested(t *testing.T) {
	conn := testdb.Open(t)
	setupMore(t, conn)
	seedMore(t, conn)

	if _, err := orm.Of[R2User](conn).With("posts.nope").Select(); err == nil {
		t.Fatal("嵌套层的未知关联应报错")
	}
}

var _ db.Conn = (*countingConn)(nil)
