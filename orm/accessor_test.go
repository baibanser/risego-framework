package orm_test

import (
	"fmt"
	"testing"

	"github.com/baibanser/risego-framework/db/mock"
	"github.com/baibanser/risego-framework/orm"
)

// Profile 演示获取器、修改器、类型转换与输出配置。
type Profile struct {
	orm.Base
	ID       int64          `db:"id" pk:"true"`
	Nickname string         `db:"nickname"`
	Password string         `db:"password"`
	Tags     []string       `db:"tags" cast:"array"`
	Extra    map[string]any `db:"extra" cast:"json"`
}

// 获取器：返回值会被 Attr / ToMap 使用，直接读字段不会触发。
func (p *Profile) GetNicknameAttr(v any) any {
	return fmt.Sprintf("<%v>", v)
}

// 修改器：SetAttr 时生效。
func (p *Profile) SetPasswordAttr(v any) any {
	return "hashed:" + fmt.Sprint(v)
}

// 虚拟字段：没有对应列，只能通过获取器产生。
func (p *Profile) GetLevelTextAttr(any) any {
	return "vip"
}

func newProfileConn() *mock.Conn {
	return &mock.Conn{
		Columns: []string{"id", "nickname", "password", "tags", "extra"},
		Data: [][]any{{
			int64(1), "张三", "secret", "a,b,c", `{"k":1}`,
		}},
	}
}

func TestCastOnDecode(t *testing.T) {
	p, err := orm.Of[Profile](newProfileConn()).Find()
	if err != nil {
		t.Fatal(err)
	}

	if len(p.Tags) != 3 || p.Tags[1] != "b" {
		t.Fatalf("array cast 失败: %#v", p.Tags)
	}
	if p.Extra["k"] != float64(1) {
		t.Fatalf("json cast 失败: %#v", p.Extra)
	}
}

func TestGetter(t *testing.T) {
	p, _ := orm.Of[Profile](newProfileConn()).Find()

	// 直读字段：原始值
	if p.Nickname != "张三" {
		t.Fatalf("字段直读应为原始值: %q", p.Nickname)
	}
	// Attr：套用获取器
	if got := p.Attr("nickname"); got != "<张三>" {
		t.Fatalf("获取器未生效: %v", got)
	}
	// 虚拟字段
	if got := p.Attr("level_text"); got != "vip" {
		t.Fatalf("虚拟字段获取器未生效: %v", got)
	}
	// 不存在的列
	if got := p.Attr("nope"); got != nil {
		t.Fatalf("未知列应返回 nil: %v", got)
	}
}

func TestSetter(t *testing.T) {
	p, _ := orm.Of[Profile](newProfileConn()).Find()

	if err := p.SetAttr("password", "123456"); err != nil {
		t.Fatal(err)
	}
	if p.Password != "hashed:123456" {
		t.Fatalf("修改器未生效: %q", p.Password)
	}

	// 类型转换也走 SetAttr
	if err := p.SetAttr("tags", "x,y"); err != nil {
		t.Fatal(err)
	}
	if len(p.Tags) != 2 || p.Tags[0] != "x" {
		t.Fatalf("SetAttr 未走 cast: %#v", p.Tags)
	}

	if err := p.SetAttr("nope", 1); err == nil {
		t.Fatal("未知列应返回错误")
	}
}

func TestToMapHiddenVisibleAppend(t *testing.T) {
	p, _ := orm.Of[Profile](newProfileConn()).Find()

	m := p.ToMap()
	if m["nickname"] != "<张三>" {
		t.Fatalf("ToMap 应套用获取器: %v", m["nickname"])
	}
	if m["password"] != "secret" {
		t.Fatalf("ToMap 字段缺失: %v", m)
	}

	// 隐藏
	p.Hidden("password")
	if _, ok := p.ToMap()["password"]; ok {
		t.Fatal("Hidden 未生效")
	}

	// 可见
	p2, _ := orm.Of[Profile](newProfileConn()).Find()
	p2.Visible("id", "nickname")
	m2 := p2.ToMap()
	if len(m2) != 2 || m2["id"] == nil {
		t.Fatalf("Visible 未生效: %v", m2)
	}

	// 追加
	p3, _ := orm.Of[Profile](newProfileConn()).Find()
	p3.Append("level_text")
	if p3.ToMap()["level_text"] != "vip" {
		t.Fatalf("Append 未生效: %v", p3.ToMap())
	}
}

// 查询级的 Hidden / Visible / Append 会自动应用到结果。
func TestModelLevelOutputConfig(t *testing.T) {
	conn := newProfileConn()
	p, err := orm.Of[Profile](conn).Hidden("password").Append("level_text").Find()
	if err != nil {
		t.Fatal(err)
	}

	m := p.ToMap()
	if _, ok := m["password"]; ok {
		t.Fatal("查询级 Hidden 未生效")
	}
	if m["level_text"] != "vip" {
		t.Fatal("查询级 Append 未生效")
	}
}
