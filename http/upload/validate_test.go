package upload_test

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/http/upload"
)

// PNG 文件头：用于让内容嗅探识别成 image/png。
var pngHeader = []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}

func pngBytes(size int) []byte {
	b := make([]byte, size)
	copy(b, pngHeader)
	return b
}

// buildRequest 构造一个带文件上传的请求。
func buildRequest(t *testing.T, field, filename string, content []byte) *http.Request {
	t.Helper()

	body := &bytes.Buffer{}
	w := multipart.NewWriter(body)
	part, err := w.CreateFormFile(field, filename)
	if err != nil {
		t.Fatalf("构造 multipart 失败: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("写入内容失败: %v", err)
	}
	_ = w.Close()

	r := httptest.NewRequest(http.MethodPost, "/upload", body)
	r.Header.Set("Content-Type", w.FormDataContentType())
	return r
}

func readFile(t *testing.T, filename string, content []byte) *upload.File {
	t.Helper()
	r := buildRequest(t, "file", filename, content)
	f, err := upload.ParseFrom(r, "file", 0)
	if err != nil {
		t.Fatalf("解析上传文件失败: %v", err)
	}
	return f
}

func TestValidateExtension(t *testing.T) {
	f := readFile(t, "a.png", pngBytes(100))

	if err := f.Validate(upload.Extensions("jpg", "png")); err != nil {
		t.Fatalf("合法扩展名应通过: %v", err)
	}

	err := f.Validate(upload.Extensions("jpg", "gif"))
	if !errors.Is(err, upload.ErrBadExtension) {
		t.Fatalf("应按扩展名拒绝: %v", err)
	}
}

func TestValidateSize(t *testing.T) {
	f := readFile(t, "a.png", pngBytes(1000))

	if err := f.Validate(upload.MaxBytes(2000)); err != nil {
		t.Fatalf("未超限应通过: %v", err)
	}
	err := f.Validate(upload.MaxBytes(500))
	if !errors.Is(err, upload.ErrTooLarge) {
		t.Fatalf("应因超限被拒: %v", err)
	}
}

// 关键安全测试：改了扩展名但内容是文本，必须被 MIME 嗅探拦下。
func TestValidateMIMESniffing(t *testing.T) {
	// 伪装成图片的 PHP 脚本 —— 经典的 webshell 上传手法
	f := readFile(t, "shell.png", []byte("<?php system($_GET['c']); ?>"))

	err := f.Validate(upload.MIMETypes(upload.ImageMIMEs()...))
	if !errors.Is(err, upload.ErrBadMIME) {
		t.Fatalf("伪装成图片的脚本必须被拒绝，实际: %v", err)
	}
}

// 真实 PNG 内容应通过 MIME 校验。
func TestValidateMIMEPassesRealImage(t *testing.T) {
	f := readFile(t, "a.png", pngBytes(500))

	if err := f.Validate(upload.MIMETypes(upload.ImageMIMEs()...)); err != nil {
		t.Fatalf("真实 PNG 应通过: %v", err)
	}
}

func TestValidateEmptyFile(t *testing.T) {
	f := readFile(t, "a.png", nil)
	if err := f.Validate(upload.Extensions("png")); !errors.Is(err, upload.ErrEmptyFile) {
		t.Fatalf("空文件应被拒绝: %v", err)
	}
}

// 组合校验：只有全部通过才算通过。
func TestValidateCombined(t *testing.T) {
	f := readFile(t, "a.png", pngBytes(1000))

	err := f.Validate(
		upload.Extensions("png"),
		upload.MIMETypes(upload.ImageMIMEs()...),
		upload.MaxBytes(2000),
	)
	if err != nil {
		t.Fatalf("全部条件满足应通过: %v", err)
	}

	// 任一不满足即失败
	err = f.Validate(
		upload.Extensions("png"),
		upload.MIMETypes(upload.ImageMIMEs()...),
		upload.MaxBytes(100),
	)
	if !errors.Is(err, upload.ErrTooLarge) {
		t.Fatalf("大小不满足应失败: %v", err)
	}
}

// 内容哈希命名：同名内容得到同一个名字（可去重），不同内容得到不同名字。
func TestHashName(t *testing.T) {
	f1 := readFile(t, "a.png", pngBytes(100))
	n1, err := f1.HashName()
	if err != nil {
		t.Fatalf("HashName 失败: %v", err)
	}
	if !strings.HasSuffix(n1, ".png") {
		t.Fatalf("应保留扩展名: %s", n1)
	}

	// 内容相同 → 名字相同
	f2 := readFile(t, "b.png", pngBytes(100))
	n2, err := f2.HashName()
	if err != nil {
		t.Fatal(err)
	}
	if n1 != n2 {
		t.Fatalf("相同内容应得到相同名字: %s vs %s", n1, n2)
	}

	// 内容不同 → 名字不同
	f3 := readFile(t, "c.png", pngBytes(200))
	n3, _ := f3.HashName()
	if n1 == n3 {
		t.Fatalf("不同内容不应同名: %s", n1)
	}
}

// 嗅探后文件流必须仍可读——否则「先校验再保存」会写入空文件。
func TestSniffDoesNotConsumeStream(t *testing.T) {
	content := pngBytes(300)
	f := readFile(t, "a.png", content)

	if err := f.Validate(upload.MIMETypes(upload.ImageMIMEs()...)); err != nil {
		t.Fatalf("校验失败: %v", err)
	}

	// 校验后仍能完整读出
	src, err := f.Open()
	if err != nil {
		t.Fatalf("打开失败: %v", err)
	}
	defer src.Close()

	buf := make([]byte, len(content))
	n, _ := src.Read(buf)
	if n != len(content) {
		t.Fatalf("校验后文件流被消费了：期望 %d 字节，实际 %d", len(content), n)
	}
}

func TestStampName(t *testing.T) {
	f := readFile(t, "a.jpg", pngBytes(10))
	n1 := f.StampName()
	if !strings.HasSuffix(n1, ".jpg") {
		t.Fatalf("应保留扩展名: %s", n1)
	}
	// 时间戳(14) + _ + 随机段(8) + .jpg —— 随机段保证同秒上传不互相覆盖
	if len(n1) != 14+1+8+4 {
		t.Fatalf("时间戳+随机段格式不符: %s", n1)
	}
	// 连续两次生成不重名（同秒调用也不行）
	if n2 := f.StampName(); n1 == n2 {
		t.Fatalf("两次生成不应重名: %s", n1)
	}
}

func TestMIMEOf(t *testing.T) {
	if upload.MIMEOf(".PNG") != "image/png" {
		t.Fatal("MIMEOf 应大小写不敏感")
	}
	if upload.MIMEOf(".unknown") != "application/octet-stream" {
		t.Fatal("未知类型应返回 octet-stream")
	}
}
