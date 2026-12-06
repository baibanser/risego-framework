package validate

import "testing"

// method 规则：HTTP 方法白名单，大小写不敏感。
func TestRuleMethod(t *testing.T) {
	v := New(Rules{"_method": "method:GET,POST"})
	data := map[string]any{"_method": "post"}
	if err := v.Check(data); err != nil {
		t.Fatalf("post 应命中 GET,POST 白名单: %v", err)
	}

	data = map[string]any{"_method": "DELETE"}
	if err := v.Check(data); err == nil {
		t.Fatal("DELETE 不应在 GET,POST 白名单内")
	} else if want := "_method的请求方式必须是 GET"; err.Error() != want {
		t.Fatalf("提示语不符: got %q want %q", err.Error(), want)
	}

	// 空值跳过（非 require 规则）
	if err := v.Check(map[string]any{}); err != nil {
		t.Fatalf("空值应跳过: %v", err)
	}
}

// allowIp / denyIp：CIDR 网段与单个 IP 混用。
func TestRuleIPList(t *testing.T) {
	v := New(Rules{
		"ip": "allowIp:10.0.0.0/8,127.0.0.1",
	})
	if err := v.Check(map[string]any{"ip": "10.1.2.3"}); err != nil {
		t.Fatalf("10.1.2.3 应在 10.0.0.0/8 内: %v", err)
	}
	if err := v.Check(map[string]any{"ip": "127.0.0.1"}); err != nil {
		t.Fatalf("单个 IP 白名单应命中: %v", err)
	}
	if err := v.Check(map[string]any{"ip": "192.168.1.1"}); err == nil {
		t.Fatal("192.168.1.1 不应在白名单内")
	}

	deny := New(Rules{"ip": "denyIp:192.168.0.0/16"})
	if err := deny.Check(map[string]any{"ip": "192.168.5.7"}); err == nil {
		t.Fatal("192.168.5.7 应被黑名单拒绝")
	}
	if err := deny.Check(map[string]any{"ip": "8.8.8.8"}); err != nil {
		t.Fatalf("8.8.8.8 不在黑名单内应通过: %v", err)
	}

	// 非法 IP：allowIp 直接不过；denyIp 也不过（无法证明不在黑名单）
	if err := deny.Check(map[string]any{"ip": "not-an-ip"}); err == nil {
		t.Fatal("非法 IP 应不通过 denyIp")
	}
	if err := v.Check(map[string]any{"ip": "not-an-ip"}); err == nil {
		t.Fatal("非法 IP 应不通过 allowIp")
	}
}

// activeUrl：域名必须能解析出 IP。裸域名与完整 URL 都支持。
//
// 负向用例刻意用非法主机名（含空格，必报错）而非不存在的域名——
// 本机 DNS 可能对任意域名抢答（运营商/公司 DNS 常见），.invalid
// 这类「理论必 NXDOMAIN」的域名在那种环境下会意外解析成功，
// 测试就不确定了。localhost 正向用例则本机必过。
func TestRuleActiveURL(t *testing.T) {
	v := New(Rules{"host": "activeUrl"})
	if err := v.Check(map[string]any{"host": "localhost"}); err != nil {
		t.Fatalf("localhost 应能解析: %v", err)
	}
	if err := v.Check(map[string]any{"host": "http://localhost:8080/api"}); err != nil {
		t.Fatalf("URL 形式应提取 host 后解析: %v", err)
	}
	if err := v.Check(map[string]any{"host": "this host has spaces"}); err == nil {
		t.Fatal("非法主机名不应通过")
	}
	if err := v.Check(map[string]any{"host": ""}); err != nil {
		t.Fatalf("空值应跳过: %v", err)
	}
}
