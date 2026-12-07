package validate

import (
	"strings"
	"testing"
)

func TestStructBasic(t *testing.T) {
	type CreateUser struct {
		Name  string `validate:"require|max:25" label:"用户名"`
		Email string `validate:"require|email"`
		Age   int    `validate:"between:1,120"`
	}

	// 通过
	if err := Struct(&CreateUser{Name: "张三", Email: "a@b.com", Age: 18}); err != nil {
		t.Fatalf("期望通过，得到 %v", err)
	}

	// label 进提示语
	err := Struct(&CreateUser{Name: "", Email: "a@b.com", Age: 18})
	if err == nil || err.Error() != "用户名不能为空" {
		t.Fatalf("期望「用户名不能为空」，得到 %v", err)
	}

	// 数值规则吃 int 字段
	err = Struct(&CreateUser{Name: "张三", Email: "a@b.com", Age: 200})
	if err == nil {
		t.Fatal("期望 between 校验失败")
	}

	// 值类型直接传入（非指针）
	if err := Struct(CreateUser{Name: "张三", Email: "a@b.com", Age: 1}); err != nil {
		t.Fatalf("值类型应可用，得到 %v", err)
	}
}

func TestStructJSONKeyAndConfirm(t *testing.T) {
	type Register struct {
		Password string `json:"password" validate:"require|min:6"`
		Confirm  string `json:"confirm" validate:"require|confirm:password" label:"确认密码"`
	}

	if err := Struct(&Register{Password: "secret123", Confirm: "secret123"}); err != nil {
		t.Fatalf("期望通过，得到 %v", err)
	}

	err := Struct(&Register{Password: "secret123", Confirm: "other"})
	if err == nil {
		t.Fatal("期望 confirm 校验失败")
	}
	// confirm 引用的是 json 键 "password"；label tag 生效
	if err.Error() != "确认密码两次输入不一致" {
		t.Fatalf("期望 confirm 消息带 label，得到 %q", err.Error())
	}
}

func TestStructAllFieldOrder(t *testing.T) {
	type Form struct {
		A string `json:"a" validate:"require"`
		B string `json:"b" validate:"require|email"`
		C string `json:"c" validate:"require"`
	}

	errs := StructAll(&Form{})
	if len(errs) != 3 {
		t.Fatalf("期望 3 条错误，得到 %d：%v", len(errs), errs)
	}
	// 按结构体声明顺序（而非键排序）：a, b, c 恰好也是字母序，换一组
	type Form2 struct {
		Z string `json:"z" validate:"require"`
		A string `json:"a" validate:"require"`
		M string `json:"m" validate:"require"`
	}
	errs = StructAll(&Form2{})
	if len(errs) != 3 || errs[0].Field != "z" || errs[1].Field != "a" || errs[2].Field != "m" {
		t.Fatalf("期望按声明顺序 z/a/m，得到 %v/%v/%v", errs[0].Field, errs[1].Field, errs[2].Field)
	}
}

func TestStructPointerAndNil(t *testing.T) {
	type Payload struct {
		Nick *string  `json:"nick" validate:"require"`
		Tags []string `json:"tags" validate:"array"`
	}

	// nil 指针 → nil 值 → require 失败
	err := Struct(&Payload{})
	if err == nil || err.Error() != "nick不能为空" {
		t.Fatalf("期望 nil 指针触发 require，得到 %v", err)
	}

	s := "abc"
	if err := Struct(&Payload{Nick: &s}); err != nil {
		t.Fatalf("非 nil 指针应通过，得到 %v", err)
	}

	// nil 切片跳过 array（空值跳过语义与轨道 A 一致）
	if err := Struct(&Payload{Nick: &s, Tags: nil}); err != nil {
		t.Fatalf("nil 切片应跳过 array，得到 %v", err)
	}
}

func TestStructValidateDashSkips(t *testing.T) {
	type Form struct {
		Name string `validate:"require"`
		Skip string `validate:"-"`
		Raw  string
	}

	errs := StructAll(&Form{})
	if len(errs) != 1 || errs[0].Field != "Name" {
		t.Fatalf("期望只有 Name 报错，得到 %v", errs)
	}
}

func TestStructFailFast(t *testing.T) {
	// 非结构体
	err := Struct("not a struct")
	if err == nil || !strings.Contains(err.Error(), "期望结构体") {
		t.Fatalf("非结构体应报错，得到 %v", err)
	}
	// nil
	err = Struct(nil)
	if err == nil {
		t.Fatal("nil 应报错")
	}
	// nil 指针
	var p *struct{ A string }
	err = Struct(p)
	if err == nil {
		t.Fatal("nil 指针应报错")
	}

	// json tag 撞键（借助嵌入展平，同一结构体内重复 tag 会被 vet 拦截）
	type DupBase struct {
		A string `json:"x"`
	}
	type Dup struct {
		DupBase
		B string `json:"x" validate:"require"`
	}
	err = Struct(&Dup{})
	if err == nil || !strings.Contains(err.Error(), "重复") {
		t.Fatalf("键重复应报错，得到 %v", err)
	}

	// 未导出字段带 validate tag
	type Hidden struct {
		A    string `validate:"require"`
		secs string `validate:"require"`
	}
	h := Hidden{A: "ok", secs: "x"} // 引用 secs，避免 staticcheck U1000
	_ = h
	err = Struct(&Hidden{A: "ok"})
	if err == nil || !strings.Contains(err.Error(), "未导出") {
		t.Fatalf("未导出字段带 tag 应报错，得到 %v", err)
	}
}

func TestStructEmbedded(t *testing.T) {
	type Base struct {
		ID string `json:"id" validate:"require"`
	}
	type Create struct {
		Base
		Name string `json:"name" validate:"require"`
	}

	if err := Struct(&Create{ID: "1", Name: "x"}); err != nil {
		t.Fatalf("嵌入结构体应展平生效，得到 %v", err)
	}
	err := Struct(&Create{Name: "x"})
	if err == nil || err.Error() != "id不能为空" {
		t.Fatalf("嵌入字段的规则应生效，得到 %v", err)
	}

	// 展平撞键 fail-fast
	type Base2 struct {
		Name string `json:"name" validate:"require"`
	}
	type Conflict struct {
		Base2
		Name string `json:"name"`
	}
	err = Struct(&Conflict{})
	if err == nil || !strings.Contains(err.Error(), "重复") {
		t.Fatalf("嵌入展平撞键应报错，得到 %v", err)
	}

	// 未导出嵌入结构体：无 tag 正常跳过；含 validate tag fail-fast
	type meta struct {
		TraceID string `json:"trace_id"`
	}
	type WithMeta struct {
		meta
		Name string `json:"name" validate:"require"`
	}
	if err := Struct(&WithMeta{Name: "x"}); err != nil {
		t.Fatalf("无 tag 的未导出嵌入结构体应跳过，得到 %v", err)
	}
	type secret struct {
		Key string `json:"key" validate:"require"`
	}
	type WithSecret struct {
		secret
		Name string `json:"name"`
	}
	err = Struct(&WithSecret{})
	if err == nil || !strings.Contains(err.Error(), "未导出嵌入结构体") {
		t.Fatalf("未导出嵌入结构体含 tag 应报错，得到 %v", err)
	}
}

func TestFromStructChain(t *testing.T) {
	type Login struct {
		Token string `json:"token" validate:"require|token" label:"令牌"`
	}

	// token 规则需要注入基准值；场景只校验 Token
	v, err := FromStruct(&Login{})
	if err != nil {
		t.Fatalf("FromStruct 报错：%v", err)
	}
	v.UseToken("expected")
	if err := v.CheckStruct(&Login{Token: "expected"}); err != nil {
		t.Fatalf("令牌匹配应通过，得到 %v", err)
	}
	err = v.CheckStruct(&Login{Token: "wrong"})
	if err == nil || err.Error() != "令牌无效或已过期，请刷新页面重试" {
		t.Fatalf("令牌不匹配应失败，得到 %v", err)
	}

	// 场景未注册照常 fail-fast
	err = v.CheckStruct(&Login{Token: "expected"}, "nope")
	if err == nil || !strings.Contains(err.Error(), "未注册") {
		t.Fatalf("未知场景应报错，得到 %v", err)
	}
}

func TestFromStructNoTagFieldsStillInData(t *testing.T) {
	type Form struct {
		Status string `json:"status" validate:"requireIf:role,admin"`
		Role   string `json:"role"`
	}

	// role=admin 时 status 必填——无 tag 的 Role 字段要进数据表才能被读到
	err := Struct(&Form{Role: "admin"})
	if err == nil {
		t.Fatal("role=admin 且 status 为空应触发 requireIf")
	}
	if err := Struct(&Form{Role: "admin", Status: "on"}); err != nil {
		t.Fatalf("status 已填应通过，得到 %v", err)
	}
	if err := Struct(&Form{Role: "guest"}); err != nil {
		t.Fatalf("role≠admin 应跳过，得到 %v", err)
	}
}
