package radix

// 路由匹配内核测试。
//
// 此前本包零测试，内核行为完全靠 root 包 route_test 间接覆盖——
// 空段错路由、参数重名失效这类内核缺陷因此漏网（审查报告 Y4/F3）。
// 本文件锚定内核级契约。

import (
	"reflect"
	"testing"
)

func reg(t *testing.T, tr *Tree, method, path, tag string) {
	t.Helper()
	tr.Add(method, path, tag)
}

func match(t *testing.T, tr *Tree, method, path string) (string, map[string]string, bool) {
	t.Helper()
	hv, vars, ok := tr.Match(method, path)
	if !ok {
		return "", vars, false
	}
	tag, isStr := hv.(string)
	if !isStr {
		t.Fatalf("handler 非测试标记: %v", hv)
	}
	return tag, vars, true
}

// 空段路径不得命中任何路由（Y4 回归）。
func TestEmptySegmentNoMatch(t *testing.T) {
	tr := New()
	reg(t, tr, "GET", "/", "root")
	reg(t, tr, "GET", "/user", "userpage")
	reg(t, tr, "GET", "/user/list", "userlist")

	for _, p := range []string{"//user", "/user//list", "//user/list", "/user//", "//"} {
		if tag, _, ok := match(t, tr, "GET", p); ok {
			t.Fatalf("空段路径 %q 错误命中 %q", p, tag)
		}
	}
}

// 单个尾斜杠仍容忍匹配（F2 语义锚定）。
func TestTrailingSlashTolerated(t *testing.T) {
	tr := New()
	reg(t, tr, "GET", "/user", "userpage")
	reg(t, tr, "GET", "/user/list", "userlist")

	if tag, _, _ := match(t, tr, "GET", "/user/"); tag != "userpage" {
		t.Fatalf("尾斜杠应容忍匹配 /user，实际 %q", tag)
	}
	if tag, _, _ := match(t, tr, "GET", "/user/list/"); tag != "userlist" {
		t.Fatalf("尾斜杠应容忍匹配 /user/list，实际 %q", tag)
	}
}

// 静态段优先于参数段。
func TestStaticWinsOverParam(t *testing.T) {
	tr := New()
	reg(t, tr, "GET", "/user/list", "static")
	reg(t, tr, "GET", "/user/:id", "param")

	if tag, _, _ := match(t, tr, "GET", "/user/list"); tag != "static" {
		t.Fatalf("静态段应优先: %q", tag)
	}
	if tag, vars, _ := match(t, tr, "GET", "/user/42"); tag != "param" || vars["id"] != "42" {
		t.Fatalf("参数段回退失败: %q %v", tag, vars)
	}
}

// 静态分支失败后回退参数分支（回溯正确性）。
func TestStaticFailFallsBackToParam(t *testing.T) {
	tr := New()
	reg(t, tr, "GET", "/user/:id/posts", "param-posts")
	reg(t, tr, "GET", "/user/list/tags", "static-tags")

	// /user/list/tags 走静态；/user/9/posts 静态分支无 posts 子节点，回退参数段
	if tag, _, _ := match(t, tr, "GET", "/user/list/tags"); tag != "static-tags" {
		t.Fatalf("静态分支应命中: %q", tag)
	}
	tag, vars, ok := match(t, tr, "GET", "/user/9/posts")
	if !ok || tag != "param-posts" || vars["id"] != "9" {
		t.Fatalf("参数回退失败: ok=%v tag=%q vars=%v", ok, tag, vars)
	}
	// 第三段不匹配（tags ≠ posts）时必须 404，而非错误命中
	if _, _, ok := match(t, tr, "GET", "/user/9/tags"); ok {
		t.Fatal("/user/9/tags 不应命中任何路由")
	}
}

// 回溯失败时已写入的参数值必须被清理。
func TestVarsRestoredOnBacktrack(t *testing.T) {
	tr := New()
	reg(t, tr, "GET", "/a/:x/b", "ab")

	_, vars, ok := match(t, tr, "GET", "/a/1/c")
	if ok {
		t.Fatal("不应命中")
	}
	if len(vars) != 0 {
		t.Fatalf("回溯失败后参数应被清理: %v", vars)
	}
}

// 同位置参数段重名：注册期 fail-fast panic（Y2 修复回归）。
func TestParamKeyConflictPanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("同位置参数段重名应 panic，实际静默通过")
		}
	}()
	tr := New()
	reg(t, tr, "GET", "/user/:id", "first")
	reg(t, tr, "GET", "/user/:uid", "second")
}

// 同名参数段重复注册是合法的幂等操作（不是冲突）。
func TestParamKeySameNameIdempotent(t *testing.T) {
	tr := New()
	reg(t, tr, "GET", "/user/:id", "a")
	reg(t, tr, "POST", "/user/:id", "b")

	if tag, _, _ := match(t, tr, "GET", "/user/5"); tag != "a" {
		t.Fatalf("同名参数段不应冲突: %q", tag)
	}
	if tag, _, _ := match(t, tr, "POST", "/user/5"); tag != "b" {
		t.Fatalf("同名参数段跨方法注册不应冲突: %q", tag)
	}
}

// HEAD 回退 GET：无专属 handler 时承接 GET，注册了专属 handler 时优先（Y7）。
func TestHeadFallsBackToGet(t *testing.T) {
	tr := New()
	reg(t, tr, "GET", "/user", "get-user")
	reg(t, tr, "HEAD", "/ping", "head-ping")
	reg(t, tr, "GET", "/ping", "get-ping")

	if tag, _, ok := match(t, tr, "HEAD", "/user"); !ok || tag != "get-user" {
		t.Fatalf("HEAD 应回退到 GET handler: ok=%v tag=%q", ok, tag)
	}
	if tag, _, ok := match(t, tr, "HEAD", "/ping"); !ok || tag != "head-ping" {
		t.Fatalf("HEAD 专属 handler 应优先: %q", tag)
	}
	// POST 不受回退影响
	if _, _, ok := match(t, tr, "POST", "/user"); ok {
		t.Fatal("POST 不应命中 GET-only 路由")
	}
}

// Allowed：路径不存在返回 nil（含空段路径，Y4 联动）。
func TestAllowedEmptySegmentNil(t *testing.T) {
	tr := New()
	reg(t, tr, "GET", "/", "root")
	reg(t, tr, "POST", "/user", "user")

	if allowed := tr.Allowed("//user"); allowed != nil {
		t.Fatalf("空段路径 Allowed 应为 nil（405 误判回归）: %v", allowed)
	}
	if allowed := tr.Allowed("/user"); !reflect.DeepEqual(allowed, []string{"POST"}) {
		t.Fatalf("Allowed 应返回已注册方法: %v", allowed)
	}
}

// Allowed：GET 路由的 Allow 头如实包含 HEAD（Y7 联动）。
func TestAllowedIncludesHeadForGet(t *testing.T) {
	tr := New()
	reg(t, tr, "GET", "/user", "user")
	reg(t, tr, "POST", "/user", "create")

	allowed := tr.Allowed("/user")
	if !reflect.DeepEqual(allowed, []string{"GET", "HEAD", "POST"}) {
		t.Fatalf("GET 注册时应自动包含 HEAD: %v", allowed)
	}
}

// 通配 Any：任意方法命中。
func TestAnyMethod(t *testing.T) {
	tr := New()
	reg(t, tr, "*", "/ping", "any")

	for _, m := range []string{"GET", "POST", "DELETE"} {
		if tag, _, ok := match(t, tr, m, "/ping"); !ok || tag != "any" {
			t.Fatalf("Any 应命中 %s", m)
		}
	}
}
