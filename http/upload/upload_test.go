package upload_test

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/http/upload"
)

func TestSaveAndSanitize(t *testing.T) {
	// 用 httptest 的请求对象构造 multipart body
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, _ := w.CreateFormFile("avatar", "../../etc/passwd.png")
	_, _ = part.Write([]byte("PNGDATA"))
	_ = w.Close()

	req := httptest.NewRequest("POST", "/upload", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())

	f, err := upload.ParseFrom(req, "avatar", 0)
	if err != nil {
		t.Fatal(err)
	}

	// 路径成分必须被剥离
	if f.Name != "passwd.png" {
		t.Fatalf("文件名未清理: %q", f.Name)
	}
	if f.Ext() != ".png" {
		t.Fatalf("扩展名不符: %q", f.Ext())
	}

	dir := t.TempDir()
	path, err := f.Save(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != dir {
		t.Fatalf("保存路径不符: %s", path)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "PNGDATA" {
		t.Fatalf("内容不符: %q", raw)
	}
	// 随机名应保留扩展名
	if filepath.Ext(path) != ".png" {
		t.Fatalf("随机名丢失扩展名: %s", path)
	}
}

func TestAllowExtRejects(t *testing.T) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, _ := w.CreateFormFile("f", "a.exe")
	_, _ = part.Write([]byte("MZ"))
	_ = w.Close()

	req := httptest.NewRequest("POST", "/u", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())

	f, err := upload.ParseFrom(req, "f", 0)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := f.Save(t.TempDir(), "", upload.AllowExt(".jpg", ".png")); err == nil {
		t.Fatal("不允许的扩展名应报错")
	} else if !strings.Contains(err.Error(), ".exe") {
		t.Fatalf("错误信息应包含扩展名: %v", err)
	}
}

func TestMaxSize(t *testing.T) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, _ := w.CreateFormFile("f", "big.txt")
	_, _ = part.Write(bytes.Repeat([]byte("a"), 2048))
	_ = w.Close()

	req := httptest.NewRequest("POST", "/u", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())

	f, _ := upload.ParseFrom(req, "f", 0)
	if _, err := f.Save(t.TempDir(), "", upload.MaxSize(1024)); err == nil {
		t.Fatal("超大小限制应报错")
	}
}

func TestMissingField(t *testing.T) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("a", "1")
	_ = w.Close()

	req := httptest.NewRequest("POST", "/u", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())

	_, err := upload.ParseFrom(req, "avatar", 0)
	if !errors.Is(err, upload.ErrNoFile) {
		t.Fatalf("缺少文件字段应返回 ErrNoFile，实际 %v", err)
	}
}

// NoOverwrite：目标已存在时返回错误，且不触碰原文件内容。
func TestSaveNoOverwrite(t *testing.T) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, _ := w.CreateFormFile("file", "a.txt")
	_, _ = part.Write([]byte("NEW"))
	_ = w.Close()

	req := httptest.NewRequest("POST", "/upload", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())

	f, err := upload.ParseFrom(req, "file", 0)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	if _, err := f.Save(dir, "a.txt", upload.NoOverwrite()); err != nil {
		t.Fatalf("首次保存应成功: %v", err)
	}
	if _, err := f.Save(dir, "a.txt", upload.NoOverwrite()); err == nil {
		t.Fatal("同名文件存在时应返回错误")
	}

	// 原文件内容必须保持第一次写入的值
	got, err := os.ReadFile(filepath.Join(dir, "a.txt"))
	if err != nil || string(got) != "NEW" {
		t.Fatalf("原文件不应被改写: %q %v", got, err)
	}
}
