package orm_test

import (
	"testing"

	"github.com/baibanser/risego-framework/db/mock"
	"github.com/baibanser/risego-framework/orm"
)

// 虚拟字段（只有获取器没有列）应出现在 ToMap 里，与 ThinkPHP 的 toArray 一致。
// 同时它的入参是 nil——需要读其他字段时从接收者取。
type ticket struct {
	orm.Base
	ID     int64  `db:"id" pk:"true"`
	Status int    `db:"status"`
	Owner  string `db:"owner"`
}

func (t *ticket) GetStatusTextAttr(any) any {
	if t.Status == 1 {
		return "已受理"
	}
	return "待处理"
}

// 有列的获取器仍然拿到列值。
func (t *ticket) GetOwnerAttr(v any) any {
	return "负责人:" + v.(string)
}

func TestVirtualGetterInToMap(t *testing.T) {
	conn := &mock.Conn{
		Columns: []string{"id", "status", "owner"},
		Data:    [][]any{{int64(1), int64(1), "张三"}},
	}

	tk, err := orm.Of[ticket](conn).Find()
	if err != nil {
		t.Fatal(err)
	}

	m := tk.ToMap()
	if m["status_text"] != "已受理" {
		t.Fatalf("虚拟字段应出现在 ToMap: %#v", m)
	}
	if m["owner"] != "负责人:张三" {
		t.Fatalf("有列字段的获取器应拿到列值: %#v", m["owner"])
	}

	// Attr 与 ToMap 一致
	if got := tk.Attr("status_text"); got != "已受理" {
		t.Fatalf("Attr 取虚拟字段不符: %v", got)
	}

	// hidden 对虚拟字段同样生效
	tk.Hidden("status_text")
	if _, ok := tk.ToMap()["status_text"]; ok {
		t.Fatal("Hidden 应能隐藏虚拟字段")
	}
}

// visible 是白名单，虚拟字段不在名单里就不输出。
func TestVirtualGetterRespectsVisible(t *testing.T) {
	conn := &mock.Conn{
		Columns: []string{"id", "status", "owner"},
		Data:    [][]any{{int64(1), int64(0), "李四"}},
	}

	tk, _ := orm.Of[ticket](conn).Find()
	tk.Visible("id")

	m := tk.ToMap()
	if len(m) != 1 || m["id"] == nil {
		t.Fatalf("visible 白名单应只保留 id: %#v", m)
	}
}
