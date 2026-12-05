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

type RUser struct {
	orm.Base
	ID   int64  `db:"id" pk:"true"`
	Name string `db:"name"`
}

func (u *RUser) Posts() *orm.HasMany[RPost] {
	return orm.HasManyOf[RPost](u, "posts", "user_id", "id")
}

func (u *RUser) Profile() *orm.HasOne[RProfile] {
	return orm.HasOneOf[RProfile](u, "profile", "user_id", "id")
}

type RPost struct {
	orm.Base
	ID     int64  `db:"id" pk:"true"`
	UserID int64  `db:"user_id"`
	Title  string `db:"title"`
}

func (p *RPost) User() *orm.BelongsTo[RUser] {
	return orm.BelongsToOf[RUser](p, "user", "user_id", "id")
}

type RProfile struct {
	orm.Base
	ID     int64  `db:"id" pk:"true"`
	UserID int64  `db:"user_id"`
	Bio    string `db:"bio"`
}

// countingConn 统计查询次数，用来证明预载真的减少了 SQL。
type countingConn struct {
	db.Conn
	queries int
}

func (c *countingConn) Query(ctx context.Context, sql string, args ...any) (db.Rows, error) {
	c.queries++
	return c.Conn.Query(ctx, sql, args...)
}

func (c *countingConn) Grammar() db.Grammar {
	if p, ok := c.Conn.(db.GrammarProvider); ok {
		return p.Grammar()
	}
	return db.DefaultGrammar
}

// ── 建表 ────────────────────────────────────────────────────────────

func setupRelations(t *testing.T, conn *pgx.Conn) {
	t.Helper()
	ctx := context.Background()

	for _, stmt := range []string{
		`DROP TABLE IF EXISTS "r_profile"`,
		`DROP TABLE IF EXISTS "r_post"`,
		`DROP TABLE IF EXISTS "r_user"`,
		`CREATE TABLE "r_user" ("id" bigserial PRIMARY KEY, "name" text NOT NULL DEFAULT '')`,
		`CREATE TABLE "r_post" (
			"id" bigserial PRIMARY KEY,
			"user_id" bigint NOT NULL,
			"title" text NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE "r_profile" (
			"id" bigserial PRIMARY KEY,
			"user_id" bigint NOT NULL,
			"bio" text NOT NULL DEFAULT ''
		)`,
	} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}

	t.Cleanup(func() {
		for _, stmt := range []string{
			`DROP TABLE IF EXISTS "r_profile"`,
			`DROP TABLE IF EXISTS "r_post"`,
			`DROP TABLE IF EXISTS "r_user"`,
		} {
			_, _ = conn.Exec(context.Background(), stmt)
		}
	})
}

// seed 建 3 个用户，前两个各有 2 篇帖子，第一个还有一个 profile。
func seed(t *testing.T, conn *pgx.Conn) {
	t.Helper()

	users := orm.Of[RUser](conn)
	posts := orm.Of[RPost](conn)
	profiles := orm.Of[RProfile](conn)

	for _, name := range []string{"alice", "bob", "carol"} {
		if err := users.Create(&RUser{Name: name}); err != nil {
			t.Fatal(err)
		}
	}

	list, _ := users.Order("id asc").Select()
	for i, u := range list {
		if i >= 2 {
			break
		}
		for j := range 2 {
			if err := posts.Create(&RPost{UserID: u.ID, Title: "post"}); err != nil {
				t.Fatal(err)
			}
			_ = j
		}
	}

	if err := profiles.Create(&RProfile{UserID: list[0].ID, Bio: "hi"}); err != nil {
		t.Fatal(err)
	}
}

// ── 用例 ────────────────────────────────────────────────────────────

func TestHasManyLazy(t *testing.T) {
	conn := testdb.Open(t)
	setupRelations(t, conn)
	seed(t, conn)

	u, err := orm.Of[RUser](conn).Where("name", "alice").Find()
	if err != nil {
		t.Fatal(err)
	}

	list, err := u.Posts().Get()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("期望 2 篇帖子，实际 %d", len(list))
	}

	// 第二次走缓存，返回同一份数据
	again, _ := u.Posts().Get()
	if len(again) != len(list) {
		t.Fatal("缓存结果不一致")
	}
	if _, ok := u.Relation("posts"); !ok {
		t.Fatal("加载后应写入关联缓存")
	}
}

func TestHasOne(t *testing.T) {
	conn := testdb.Open(t)
	setupRelations(t, conn)
	seed(t, conn)

	u, _ := orm.Of[RUser](conn).Where("name", "alice").Find()
	p, err := u.Profile().Get()
	if err != nil {
		t.Fatal(err)
	}
	if p == nil || p.Bio != "hi" {
		t.Fatalf("一对一关联不符: %+v", p)
	}

	// 没有 profile 的用户返回 nil
	bob, _ := orm.Of[RUser](conn).Where("name", "bob").Find()
	none, err := bob.Profile().Get()
	if err != nil {
		t.Fatal(err)
	}
	if none != nil {
		t.Fatalf("不存在时应返回 nil: %+v", none)
	}
}

func TestBelongsTo(t *testing.T) {
	conn := testdb.Open(t)
	setupRelations(t, conn)
	seed(t, conn)

	p, _ := orm.Of[RPost](conn).Order("id asc").Find()
	u, err := p.User().Get()
	if err != nil {
		t.Fatal(err)
	}
	if u == nil || u.Name != "alice" {
		t.Fatalf("从属关联不符: %+v", u)
	}
}

// 预载：N 条父记录只应产生 2 条 SQL（父查询 + 子查询）。
func TestPreloadAvoidsNPlusOne(t *testing.T) {
	conn := testdb.Open(t)
	setupRelations(t, conn)
	seed(t, conn)

	counting := &countingConn{Conn: conn}
	list, err := orm.Of[RUser](counting).With("posts").Order("id asc").Select()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Fatalf("期望 3 个用户，实际 %d", len(list))
	}

	if counting.queries != 2 {
		t.Fatalf("预载应只查 2 次，实际 %d 次", counting.queries)
	}

	for i, u := range list {
		v, ok := u.Relation("posts")
		if !ok {
			t.Fatalf("用户 %d 未预载 posts", i)
		}
		posts := v.([]*RPost)
		switch i {
		case 0, 1:
			if len(posts) != 2 {
				t.Fatalf("用户 %d 应有 2 篇帖子，实际 %d", i, len(posts))
			}
		case 2:
			if len(posts) != 0 {
				t.Fatalf("用户 %d 不应有帖子", i)
			}
		}
	}
}

// 对照：逐条惰性加载会产生 N+1。
func TestLazyCausesNPlusOne(t *testing.T) {
	conn := testdb.Open(t)
	setupRelations(t, conn)
	seed(t, conn)

	counting := &countingConn{Conn: conn}
	users, err := orm.Of[RUser](counting).Order("id asc").Select()
	if err != nil {
		t.Fatal(err)
	}

	before := counting.queries
	for _, u := range users {
		if _, err := u.Posts().Get(); err != nil {
			t.Fatal(err)
		}
	}

	if got := counting.queries - before; got != 3 {
		t.Fatalf("惰性加载应产生 3 次额外查询，实际 %d", got)
	}
}

// 预载 BelongsTo 同样只查 2 次。
func TestPreloadBelongsTo(t *testing.T) {
	conn := testdb.Open(t)
	setupRelations(t, conn)
	seed(t, conn)

	counting := &countingConn{Conn: conn}
	posts, err := orm.Of[RPost](counting).With("user").Select()
	if err != nil {
		t.Fatal(err)
	}
	if counting.queries != 2 {
		t.Fatalf("预载 belongsTo 应查 2 次，实际 %d", counting.queries)
	}

	for _, p := range posts {
		v, ok := p.Relation("user")
		if !ok {
			t.Fatal("未预载 user")
		}
		if u, _ := v.(*RUser); u == nil {
			t.Fatal("user 为空")
		}
	}
}

// 找不到的关联名应报错，而不是静默返回空。
func TestUnknownRelation(t *testing.T) {
	conn := testdb.Open(t)
	setupRelations(t, conn)

	if _, err := orm.Of[RUser](conn).With("nope").Select(); err == nil {
		t.Fatal("未知关联应报错")
	}
}
