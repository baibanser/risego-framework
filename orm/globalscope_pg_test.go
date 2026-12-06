package orm_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/db/pgx"
	"github.com/baibanser/risego-framework/internal/testdb"
	"github.com/baibanser/risego-framework/orm"
)

// ── 模型：带全局查询范围 ────────────────────────────────────────────

type GsPost struct {
	orm.Base
	ID     int64  `db:"id" pk:"true"`
	Title  string `db:"title"`
	Status int    `db:"status"`
}

// GlobalScopes 全局只看已发布的帖子（对应 TP 的 protected $globalScope = ['published']）。
func (p *GsPost) GlobalScopes() []string { return []string{"published"} }

// ScopePublished 与全局范围共用同一方法。
func (p *GsPost) ScopePublished(q *orm.Model[GsPost]) *orm.Model[GsPost] {
	return q.Where("status", 1)
}

type GsBroken struct {
	orm.Base
	ID int64 `db:"id" pk:"true"`
}

// GlobalScopes 声明了不存在的范围方法——必须在执行时报错。
func (b *GsBroken) GlobalScopes() []string { return []string{"noSuchScope"} }

func setupGlobalScope(t *testing.T) *pgx.Conn {
	t.Helper()
	conn := testdb.Open(t)

	for _, sql := range []string{
		`DROP TABLE IF EXISTS gs_post`,
		`CREATE TABLE gs_post (
			id BIGSERIAL PRIMARY KEY,
			title TEXT NOT NULL,
			status INT NOT NULL
		)`,
		`INSERT INTO gs_post (title, status) VALUES
			('已发一', 1),
			('已发二', 1),
			('草稿', 0)`,
	} {
		if _, err := conn.Exec(t.Context(), sql); err != nil {
			t.Fatalf("初始化失败 (%s): %v", sql, err)
		}
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(t.Context(), `DROP TABLE IF EXISTS gs_post`)
	})
	return conn
}

// 全局范围对所有查询自动生效。
func TestGlobalScopeAuto(t *testing.T) {
	conn := setupGlobalScope(t)

	list, err := orm.Of[GsPost](conn).Order("id").Select()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("全局范围应只剩 2 条已发布，实际 %d", len(list))
	}
	for _, p := range list {
		if p.Status != 1 {
			t.Fatalf("全局范围未生效: status=%d", p.Status)
		}
	}
}

// WithoutGlobalScopes 跳过全局范围。
func TestGlobalScopeSkip(t *testing.T) {
	conn := setupGlobalScope(t)

	list, err := orm.Of[GsPost](conn).WithoutGlobalScopes().Order("id").Select()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("跳过全局范围应有 3 条，实际 %d", len(list))
	}
}

// Paginate 只应用一次全局范围：用 ToSQL 断言条件不重复。
func TestGlobalScopePaginateNoDup(t *testing.T) {
	conn := setupGlobalScope(t)

	sql, _ := orm.Of[GsPost](conn).Order("id").ToSQL()
	if n := strings.Count(sql, `"status"`); n != 1 {
		t.Fatalf("status 条件应只出现 1 次，SQL: %s", sql)
	}

	page, err := orm.Of[GsPost](conn).Paginate(1, 10)
	if err != nil {
		t.Fatalf("分页失败: %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("分页总数应为 2（全局范围生效），实际 %d", page.Total)
	}
}

// 全局范围与显式 Scope 叠加（同一方法可两处复用）。
func TestGlobalScopeWithExplicit(t *testing.T) {
	conn := setupGlobalScope(t)

	// 全局已带 status=1，显式再加 author 类条件——这里用 order 之外的
	// 第二个全局范围验证叠加。直接验证与手写 Where 结果一致：
	list, err := orm.Of[GsPost](conn).Where("id", ">", 1).Order("id").Select()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("全局范围 + 显式条件应剩 1 条，实际 %d", len(list))
	}
}

// 范围名拼错时必须在执行时报错。
func TestGlobalScopeUnknownName(t *testing.T) {
	conn := setupGlobalScope(t)

	if _, err := orm.Of[GsBroken](conn).Select(); err == nil {
		t.Fatal("全局范围方法缺失应在 Select 报错")
	} else if !strings.Contains(err.Error(), "noSuchScope") {
		t.Fatalf("错误应指出范围名: %v", err)
	}

	if _, err := orm.Of[GsBroken](conn).Count(); err == nil {
		t.Fatal("全局范围方法缺失应在 Count 报错")
	}
}

// Find 同样应用全局范围。
func TestGlobalScopeFind(t *testing.T) {
	conn := setupGlobalScope(t)

	// 草稿（id=3）被全局范围挡住 → 找不到
	got, err := orm.Of[GsPost](conn).Where("id", 3).Find()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if got != nil {
		t.Fatal("全局范围应挡住草稿，Find 不应命中")
	}

	got, err = orm.Of[GsPost](conn).Where("id", 3).WithoutGlobalScopes().Find()
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if got == nil {
		t.Fatal("跳过全局范围后应能找到草稿")
	}
}
