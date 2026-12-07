package binding_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/http/binding"
)

func TestBindBasicTypes(t *testing.T) {
	type Req struct {
		Name  string  `form:"name"`
		Age   int     `form:"age"`
		Score float64 `form:"score"`
		VIP   bool    `form:"vip"`
	}

	var r Req
	err := binding.Struct(map[string]any{
		"name":  "张三",
		"age":   "18", // 表单来的都是字符串
		"score": "9.5",
		"vip":   "true",
	}, &r)
	if err != nil {
		t.Fatal(err)
	}

	if r.Name != "张三" || r.Age != 18 || r.Score != 9.5 || !r.VIP {
		t.Fatalf("绑定结果不符: %+v", r)
	}
}

// 没有 tag 时按蛇形字段名匹配。
func TestSnakeFallback(t *testing.T) {
	type Req struct {
		UserName string
		UserID   int64
	}

	var r Req
	if err := binding.Struct(map[string]any{
		"user_name": "lisi",
		"user_id":   float64(7), // JSON 数字
	}, &r); err != nil {
		t.Fatal(err)
	}

	if r.UserName != "lisi" || r.UserID != 7 {
		t.Fatalf("蛇形匹配失败: %+v", r)
	}
}

func TestJSONTagWins(t *testing.T) {
	type Req struct {
		Nick string `json:"nickname" form:"nick"`
	}

	var r Req
	if err := binding.Struct(map[string]any{"nick": "a"}, &r); err != nil {
		t.Fatal(err)
	}
	if r.Nick != "a" {
		t.Fatalf("form tag 应优先: %+v", r)
	}
}

func TestPointerAndSlice(t *testing.T) {
	type Req struct {
		Age  *int     `form:"age"`
		Tags []string `form:"tags"`
	}

	var r Req
	if err := binding.Struct(map[string]any{
		"age":  "20",
		"tags": []any{"a", "b"},
	}, &r); err != nil {
		t.Fatal(err)
	}

	if r.Age == nil || *r.Age != 20 {
		t.Fatalf("指针字段未绑定: %+v", r)
	}
	if len(r.Tags) != 2 || r.Tags[1] != "b" {
		t.Fatalf("切片未绑定: %+v", r.Tags)
	}
}

// 缺失字段保持零值，不报错。
func TestMissingField(t *testing.T) {
	type Req struct {
		Name string `form:"name"`
		Age  int    `form:"age"`
	}

	var r Req
	if err := binding.Struct(map[string]any{"name": "a"}, &r); err != nil {
		t.Fatal(err)
	}
	if r.Age != 0 {
		t.Fatalf("缺失字段应为零值: %+v", r)
	}
}

func TestErrors(t *testing.T) {
	var notPtr int
	if err := binding.Struct(nil, notPtr); err == nil {
		t.Fatal("非指针应报错")
	}

	var nilPtr *int
	if err := binding.Struct(nil, nilPtr); err == nil {
		t.Fatal("nil 指针应报错")
	}

	type Req struct {
		Age int `form:"age"`
	}
	var r Req
	err := binding.Struct(map[string]any{"age": "not-a-number"}, &r)
	if err == nil {
		t.Fatal("类型转换失败应报错")
	}
	if !strings.Contains(err.Error(), "Age") {
		t.Fatalf("错误信息应指出字段名: %v", err)
	}
}

func TestSnake(t *testing.T) {
	cases := map[string]string{
		"UserName":  "user_name",
		"UserID":    "user_id",
		"ID":        "id",
		"Simple":    "simple",
		"HTTPSAuth": "https_auth",
	}
	for in, want := range cases {
		if got := binding.Snake(in); got != want {
			t.Fatalf("Snake(%q) want %q got %q", in, want, got)
		}
	}
}

// uint 系数值（如 cache 解码出的 uint64）绑定到 int / uint 字段。
// 与 cache codec 的 uint 分支（K-2 修复）保持同类覆盖。
func TestBindUintSources(t *testing.T) {
	type Req struct {
		Num  int     `form:"num"`
		UNum uint    `form:"unum"`
		Flt  float64 `form:"flt"`
		Flag bool    `form:"flag"`
	}
	var r Req
	err := binding.Struct(map[string]any{
		"num":  uint64(42),
		"unum": uint(7),
		"flt":  uint16(3),
		"flag": uint8(1),
	}, &r)
	if err != nil {
		t.Fatalf("uint 系来源应可绑定: %v", err)
	}
	if r.Num != 42 || r.UNum != 7 || r.Flt != 3 || !r.Flag {
		t.Fatalf("绑定结果不符: %+v", r)
	}
}
