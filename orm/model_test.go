package orm_test

import (
	"testing"

	"github.com/baibanser/risego-framework/db/mock"
	"github.com/baibanser/risego-framework/orm"
)

// User 是最小可用模型：嵌入 Base 后即可获得 Save/Delete。
type User struct {
	orm.Base
	ID   int64  `db:"id" pk:"true"`
	Name string `db:"name"`
	Age  int    `db:"age"`
}

func newConn() *mock.Conn {
	return &mock.Conn{
		Columns:  []string{"id", "name", "age"},
		Data:     [][]any{{int64(1), "张三", int64(18)}},
		InsertID: 42,
		Affected: 1,
	}
}

// S1：泛型模型的查询形态与解码。
func TestFindDecode(t *testing.T) {
	conn := newConn()

	u, err := orm.Of[User](conn).Where("id", 1).Find()
	if err != nil {
		t.Fatal(err)
	}
	if u == nil {
		t.Fatal("期望找到记录")
	}
	if u.ID != 1 || u.Name != "张三" || u.Age != 18 {
		t.Fatalf("解码结果不符: %+v", u)
	}

	want := `SELECT * FROM "user" WHERE "id" = $1 LIMIT 1`
	if conn.LastSQL() != want {
		t.Fatalf("SQL 不符\nwant: %s\n got: %s", want, conn.LastSQL())
	}
}

func TestFindNotFound(t *testing.T) {
	conn := &mock.Conn{Columns: []string{"id"}, Data: nil}

	u, err := orm.Of[User](conn).Where("id", 999).Find()
	if err != nil {
		t.Fatal(err)
	}
	if u != nil {
		t.Fatalf("期望 nil，实际 %+v", u)
	}
}

func TestSelect(t *testing.T) {
	conn := newConn()
	conn.Data = [][]any{
		{int64(1), "张三", int64(18)},
		{int64(2), "李四", int64(20)},
	}

	list, err := orm.Of[User](conn).Where("age", ">=", 18).Order("id asc").Select()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("期望 2 条，实际 %d", len(list))
	}
	if list[1].Name != "李四" {
		t.Fatalf("第二条解码错误: %+v", list[1])
	}
}

// 嵌入 Base 的 Save：自动判定 INSERT / UPDATE，并回填主键。
func TestBaseSaveAndDelete(t *testing.T) {
	conn := newConn()
	m := orm.Of[User](conn)

	// 1) 查询得到对象，改字段后 Save → UPDATE
	u, err := m.Where("id", 1).Find()
	if err != nil {
		t.Fatal(err)
	}
	if !u.Exists() {
		t.Fatal("查询结果应标记为已存在")
	}

	u.Name = "张三改"
	if err := u.Save(); err != nil {
		t.Fatal(err)
	}
	// 脏检查：只更新改动过的字段（age 没改，不应出现在 SET 里）
	want := `UPDATE "user" SET "name" = $1 WHERE "id" = $2`
	if conn.LastSQL() != want {
		t.Fatalf("UPDATE SQL 不符\nwant: %s\n got: %s", want, conn.LastSQL())
	}

	// 2) 新建对象，Save → INSERT ... RETURNING，并回填 ID
	fresh := &User{Name: "王五", Age: 30}
	if fresh.Exists() {
		t.Fatal("新对象不应标记为已存在")
	}
	if err := m.Create(fresh); err != nil {
		t.Fatal(err)
	}
	if fresh.ID != 42 {
		t.Fatalf("主键未回填，实际 %d", fresh.ID)
	}
	wantInsert := `INSERT INTO "user" ("age", "name") VALUES ($1, $2) RETURNING "id"`
	if conn.LastSQL() != wantInsert {
		t.Fatalf("INSERT SQL 不符\nwant: %s\n got: %s", wantInsert, conn.LastSQL())
	}

	// 3) Delete
	if err := fresh.Delete(); err != nil {
		t.Fatal(err)
	}
	if fresh.Exists() {
		t.Fatal("删除后应标记为不存在")
	}
}

// 链式调用不能互相污染——这是写时复制语义的关键验证。
func TestModelChainIsolation(t *testing.T) {
	conn := newConn()
	base := orm.Of[User](conn)
	_ = base.Where("id", 1)
	_ = base.Where("id", 2)

	sql, _ := base.ToSQL()
	if sql != `SELECT * FROM "user"` {
		t.Fatalf("基查询被污染: %s", sql)
	}
}

func TestCreateWithExplicitPK(t *testing.T) {
	conn := newConn()
	u := &User{ID: 100, Name: "有主键"}

	if err := orm.Of[User](conn).Create(u); err != nil {
		t.Fatal(err)
	}
	want := `INSERT INTO "user" ("age", "id", "name") VALUES ($1, $2, $3) RETURNING "id"`
	if conn.LastSQL() != want {
		t.Fatalf("显式主键的 INSERT 不符\nwant: %s\n got: %s", want, conn.LastSQL())
	}
}

// 表名推断：UserProfile → user_profile，UserID → user_id。
type UserProfile struct {
	orm.Base
	ID     int64 `db:"id" pk:"true"`
	UserID int64
}

func TestTableNameInference(t *testing.T) {
	conn := newConn()
	conn.Columns = []string{"id", "user_id"}
	conn.Data = [][]any{{int64(1), int64(7)}}

	p, err := orm.Of[UserProfile](conn).Find()
	if err != nil {
		t.Fatal(err)
	}
	if p == nil || p.UserID != 7 {
		t.Fatalf("解码失败: %+v", p)
	}
	if want := `SELECT * FROM "user_profile" LIMIT 1`; conn.LastSQL() != want {
		t.Fatalf("表名推断不符\nwant: %s\n got: %s", want, conn.LastSQL())
	}
}
