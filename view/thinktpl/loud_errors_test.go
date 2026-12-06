package thinktpl

import (
	"strings"
	"testing"
)

// 静默错误是本引擎最危险的一类缺陷：编译通过、渲染为空、不报任何错误。
// 这组测试把每一类都钉死成「必须编译失败」。
func TestUnsupportedExpressionFailsLoudly(t *testing.T) {
	cases := []struct {
		name string
		tpl  string
	}{
		{"三元", `{$status ? 'yes' : 'no'}`},
		{"算术加法", `{$price + $num}`},
		{"算术减法", `{$a-$b}`},
		{"算术乘法", `{$a*2}`},
		{"字符串拼接", `{$a . $b}`},
		{"系统变量 Think", `{$Think.get.id}`},
		{"系统变量 Request", `{$Request.param.id}`},
		{"系统变量 Session", `{$Session.user}`},
		{"变量名带括号", `{$user(name)}`},
		{"变量名带引号", `{$user['name']}`},
		{"变量名带分号", `{$a;$b}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Compile(tc.tpl)
			if err == nil {
				t.Fatalf("应编译失败，实际通过了：%s", tc.tpl)
			}
			if !strings.Contains(err.Error(), "thinktpl") {
				t.Fatalf("错误信息应标明来源：%v", err)
			}
		})
	}
}

// 合法的路径必须继续工作——收紧校验不能误伤正常模板。
func TestValidPathsStillWork(t *testing.T) {
	cases := []string{
		`{$name}`,
		`{$user.nickname}`,
		`{$list.0.title}`,
		`{$data.user_name}`,
		`{$data.user-name}`, // 连字符是合法字段名
		`{$a.b.c.d}`,
		`{$name|default='游客'}`,
		`{$html|raw}`,
		`{:$x}`,
	}
	for _, tpl := range cases {
		if _, err := Compile(tpl); err != nil {
			t.Fatalf("合法模板被误判：%s → %v", tpl, err)
		}
	}
}

// volist 的 offset / length / empty 三个属性必须真的生效。
func TestVolistOffsetLengthEmpty(t *testing.T) {
	src := `{volist name="list" id="vo" offset="1" length="2"}{$vo}{/volist}`
	out, err := Compile(src)
	if err != nil {
		t.Fatalf("编译失败: %v", err)
	}
	if !strings.Contains(out, "slice") {
		t.Fatalf("offset/length 应编译成 slice：%s", out)
	}

	// 空列表提示
	src = `{volist name="list" id="vo" empty="暂无数据"}{$vo}{/volist}`
	out, err = Compile(src)
	if err != nil {
		t.Fatalf("编译失败: %v", err)
	}
	if !strings.Contains(out, "暂无数据") {
		t.Fatalf("empty 文本丢失：%s", out)
	}
	if !strings.Contains(out, "is_empty") {
		t.Fatalf("empty 应编译成判空：%s", out)
	}
}

// 未知属性必须报错，不能静默忽略（否则数据不对还不报错）。
func TestVolistUnknownAttrFails(t *testing.T) {
	_, err := Compile(`{volist name="list" id="vo" lengthh="2"}{$vo}{/volist}`)
	if err == nil {
		t.Fatal("拼错的属性名应报错")
	}
	if !strings.Contains(err.Error(), "不支持属性") {
		t.Fatalf("错误信息应指出属性问题：%v", err)
	}
}

// mod 未实现，必须明确拒绝而不是当没写。
func TestVolistModRejected(t *testing.T) {
	_, err := Compile(`{volist name="list" id="vo" mod="2"}{$vo}{/volist}`)
	if err == nil {
		t.Fatal("mod 属性应显式报错")
	}
}
