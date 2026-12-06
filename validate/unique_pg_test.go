package validate_test

import (
	"testing"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/internal/testdb"
	"github.com/baibanser/risego-framework/validate"
)

// unique 规则要在真实库上验证：占位符编号、表名引用、排除自身的条件，
// 任何一处错了都只会「恰好不报错」或者「永远报重复」。
func TestUniqueAgainstPG(t *testing.T) {
	conn := testdb.Open(t)

	_, err := conn.Exec(t.Context(), `DROP TABLE IF EXISTS uv_user`)
	if err != nil {
		t.Fatalf("清理失败: %v", err)
	}
	_, err = conn.Exec(t.Context(), `
		CREATE TABLE uv_user (
			id BIGSERIAL PRIMARY KEY,
			email TEXT NOT NULL,
			nickname TEXT NOT NULL
		);
		INSERT INTO uv_user (email, nickname) VALUES
			('taken@example.com', 'alice'),
			('other@example.com', 'bob');
	`)
	if err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	defer func() { _, _ = conn.Exec(t.Context(), `DROP TABLE IF EXISTS uv_user`) }()

	rules := validate.Rules{"email": "require|unique:uv_user,email"}

	// 1. 已存在的邮箱 → 失败
	v := validate.New(rules).UseDB(conn)
	err = v.Check(map[string]any{"email": "taken@example.com"})
	if err == nil {
		t.Fatal("重复邮箱应校验失败")
	}
	ve, ok := err.(*validate.ValidationError)
	if !ok || ve.Rule != "unique" {
		t.Fatalf("错误类型不符: %#v", err)
	}

	// 2. 未使用的邮箱 → 通过
	if err := v.Check(map[string]any{"email": "fresh@example.com"}); err != nil {
		t.Fatalf("新邮箱应通过: %v", err)
	}

	// 3. 编辑场景：排除自己。alice 的 id 是 1
	rulesExclude := validate.Rules{"email": "require|unique:uv_user,email,1,id"}
	v = validate.New(rulesExclude).UseDB(conn)
	if err := v.Check(map[string]any{"email": "taken@example.com"}); err != nil {
		t.Fatalf("排除自身后应通过: %v", err)
	}

	// 4. 换成别人的 id 排除，仍应判重复（说明排除条件真的生效，不是恒通过）
	v = validate.New(validate.Rules{"email": "unique:uv_user,email,2,id"}).UseDB(conn)
	if err := v.Check(map[string]any{"email": "taken@example.com"}); err == nil {
		t.Fatal("排除的是别人，应仍然判重复")
	}

	// 5. 自定义列名：nickname 唯一
	v = validate.New(validate.Rules{"name": "unique:uv_user,nickname"}).UseDB(conn)
	if err := v.Check(map[string]any{"name": "alice"}); err == nil {
		t.Fatal("重复 nickname 应失败")
	}

	// 6. 不存在的表 → 返回数据库错误，而不是当作「唯一」
	v = validate.New(validate.Rules{"email": "unique:not_exist_table,email"}).UseDB(conn)
	err = v.Check(map[string]any{"email": "x@y.com"})
	if err == nil {
		t.Fatal("表不存在时应报错")
	}

	_ = db.Table(conn, "uv_user") // 保证 db 包被引用（表驱动测试的依赖）
}
