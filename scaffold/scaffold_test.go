package scaffold_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/scaffold"
)

func TestCreate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo")

	err := scaffold.Create(dir, scaffold.Options{
		Module:        "github.com/me/demo",
		Name:          "demo",
		FrameworkPath: "/tmp/framework",
	})
	if err != nil {
		t.Fatal(err)
	}

	expected := []string{
		"go.mod",
		"main.go",
		"README.md",
		".env.example",
		".gitignore",
		"config/app.yaml",
		"config/database.yaml",
		"route/web.go",
		"route/gen.go",
		"app/cmd/hello.go",
		"view/index/index.html",
		"config/view.yaml",
		"app/index/controller/index.go",
	}

	for _, f := range expected {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("缺少文件 %s: %v", f, err)
		}
	}

	// 占位符必须全部替换
	raw, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	gomod := string(raw)
	if strings.Contains(gomod, "__MODULE__") || strings.Contains(gomod, "__REPLACE__") {
		t.Fatalf("go.mod 占位符未替换:\n%s", gomod)
	}
	if !strings.Contains(gomod, "module github.com/me/demo") {
		t.Fatalf("module 路径不对:\n%s", gomod)
	}
	if !strings.Contains(gomod, "replace github.com/baibanser/risego-framework => /tmp/framework") {
		t.Fatalf("replace 未写入:\n%s", gomod)
	}

	// 配置文件里的应用名
	appYaml, _ := os.ReadFile(filepath.Join(dir, "config", "app.yaml"))
	if !strings.Contains(string(appYaml), "name: demo") {
		t.Fatalf("应用名占位符未替换:\n%s", appYaml)
	}

	// 入口与路由的 import 路径
	mainGo, _ := os.ReadFile(filepath.Join(dir, "main.go"))
	if !strings.Contains(string(mainGo), `"github.com/me/demo/route"`) {
		t.Fatalf("main.go 的 import 路径不对:\n%s", mainGo)
	}
}

func TestCreateNonEmptyDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := scaffold.Create(dir, scaffold.Options{Module: "demo"}); err == nil {
		t.Fatal("非空目录应报错")
	}
}

// 不指定 FrameworkPath 时不应出现 replace 行。
func TestCreateWithoutFrameworkPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo")
	if err := scaffold.Create(dir, scaffold.Options{Module: "demo"}); err != nil {
		t.Fatal(err)
	}

	raw, _ := os.ReadFile(filepath.Join(dir, "go.mod"))
	if strings.Contains(string(raw), "replace ") {
		t.Fatalf("不应写入 replace:\n%s", raw)
	}
}

func TestControllerGeneration(t *testing.T) {
	cases := []struct {
		in       string
		file     string
		typeName string
	}{
		{"user", "user.go", "User"},
		{"User", "user.go", "User"},
		{"user_profile", "user_profile.go", "UserProfile"},
		{"OrderItem", "order_item.go", "OrderItem"},
	}

	for _, c := range cases {
		rel, content, err := scaffold.Controller("index", c.in)
		if err != nil {
			t.Fatal(err)
		}
		if want := "app/index/controller/" + c.file; rel != want {
			t.Fatalf("Controller(%q) 路径 want %q got %q", c.in, want, rel)
		}
		if !strings.Contains(string(content), "type "+c.typeName+" struct{}") {
			t.Fatalf("Controller(%q) 类型名不对:\n%s", c.in, content)
		}
	}
}

func TestRouteSnippet(t *testing.T) {
	got := scaffold.RouteSnippet("index", "user")
	for _, want := range []string{
		"user := controller.NewUser()",
		`app.Get("/user/:id", user.Show).Name("user.show")`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("片段缺少 %q:\n%s", want, got)
		}
	}
}

func TestCamelSnake(t *testing.T) {
	if got := scaffold.Camel("user_profile"); got != "UserProfile" {
		t.Fatalf("Camel: %q", got)
	}
	if got := scaffold.Snake("UserProfile"); got != "user_profile" {
		t.Fatalf("Snake: %q", got)
	}
	if got := scaffold.Snake("UserID"); got != "user_id" {
		t.Fatalf("Snake 连续大写: %q", got)
	}
}

// T9 回归：操作系统垃圾文件不得进新项目。embed 用 all: 前缀，
// Finder 在 skeleton 目录留下的 .DS_Store 会被打进二进制；
// 生成侧兜底过滤，双保险。
func TestCreateSkipsJunkFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo")

	if err := scaffold.Create(dir, scaffold.Options{Module: "demo"}); err != nil {
		t.Fatal(err)
	}

	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		switch info.Name() {
		case ".DS_Store", "Thumbs.db", "desktop.ini":
			t.Errorf("垃圾文件进了新项目: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
