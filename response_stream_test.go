package rise_test

// 响应流式链路测试（外部测试包）：下载、io.Reader 透传、*template.HTML。
// 内部实现细节（contentDisposition）的测试在 response_download_test.go。

import (
	"errors"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/risetest"
)

func TestDownloadDirectory(t *testing.T) {
	r := rise.Download(t.TempDir())
	if r.Status != http.StatusNotFound {
		t.Fatalf("目录应返回 404, got %d", r.Status)
	}
}

// TestDownloadStreamsNotLoaded 验证 Download 不再把整个文件读进内存：
// 构造期只有 os.Open + Stat，Body 为空——写出时的内容来自 io.Copy / ServeContent。
func TestDownloadStreamsNotLoaded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.csv")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := rise.Download(path)
	if r.Content == nil {
		t.Fatal("流式 Download 应设置 Content，而不是把内容塞进 Body")
	}
	if len(r.Body) != 0 {
		t.Fatalf("流式 Download 不应预读内容进 Body, got %d bytes", len(r.Body))
	}
	if r.ModTime.IsZero() {
		t.Fatal("应携带文件 ModTime（供条件请求判定）")
	}
}

// TestDownloadRangeViaApp 走完整请求链路：可 Seek 的 Content 应升级为
// http.ServeContent——Range 请求得到 206 与正确的字节区间。
func TestDownloadRangeViaApp(t *testing.T) {
	app := risetest.New(t)
	path := filepath.Join(t.TempDir(), "data.bin")
	payload := "0123456789abcdef" // 16 字节
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	app.Get("/dl", func(c *rise.Context) (any, error) {
		return rise.Download(path), nil
	})

	// 完整下载
	w := app.Client().Get("/dl")
	app.Client().AssertStatus(w, http.StatusOK)
	if got := w.Body.String(); got != payload {
		t.Fatalf("完整下载内容 = %q", got)
	}
	if cl := w.Header().Get("Content-Length"); cl != "16" {
		t.Fatalf("Content-Length = %q, want 16", cl)
	}

	// Range：只要前 4 字节 → 206
	w = app.Client().RequestWith(http.MethodGet, "/dl", map[string]string{"Range": "bytes=0-3"})
	app.Client().AssertStatus(w, http.StatusPartialContent)
	if got := w.Body.String(); got != "0123" {
		t.Fatalf("Range 0-3 内容 = %q, want 0123", got)
	}
	if cr := w.Header().Get("Content-Range"); cr != "bytes 0-3/16" {
		t.Fatalf("Content-Range = %q", cr)
	}

	// Last-Modified 来自文件 ModTime（条件请求的基础）
	if lm := w.Header().Get("Last-Modified"); lm == "" {
		t.Fatal("应带 Last-Modified")
	}
}

// TestNegotiateReaderStreams 验证 doc.go 承诺的「io.Reader → 流式透传」：
// 此前缺分支，reader 会被 json.Marshal 成 {} 静默输出。
func TestNegotiateReaderStreams(t *testing.T) {
	app := risetest.New(t)
	app.Get("/stream", func(c *rise.Context) (any, error) {
		// MultiReader 不可 Seek——Content-Length 无法预知，应走 chunked
		return io.MultiReader(strings.NewReader("chunk-1"), strings.NewReader("chunk-2")), nil
	})

	w := app.Client().Get("/stream")
	app.Client().AssertStatus(w, http.StatusOK)
	if got := w.Body.String(); got != "chunk-1chunk-2" {
		t.Fatalf("流式透传内容 = %q", got)
	}
	if ct := w.Header().Get("Content-Type"); ct != rise.TypeBin {
		t.Fatalf("Content-Type = %q", ct)
	}
	if cl := w.Header().Get("Content-Length"); cl != "" {
		t.Fatalf("不可 Seek 的流式不应伪称 Content-Length, got %q", cl)
	}
}

// TestNegotiateTemplateHTMLPtr 验证 *template.HTML 直出（文档承诺过，
// 此前会静默落进 JSON 分支）。
func TestNegotiateTemplateHTMLPtr(t *testing.T) {
	app := risetest.New(t)
	app.Get("/t", func(c *rise.Context) (any, error) {
		v := template.HTML("<b>ok</b>")
		return &v, nil
	})

	w := app.Client().Get("/t")
	app.Client().AssertStatus(w, http.StatusOK)
	if got := w.Body.String(); got != "<b>ok</b>" {
		t.Fatalf("*template.HTML 应直出, got %q", got)
	}
	if ct := w.Header().Get("Content-Type"); ct != rise.TypeHTML {
		t.Fatalf("Content-Type = %q", ct)
	}
}

// TestWriteToContentLengthWithoutRequest 验证无请求上下文的独立路径：
// 可 Seek 的 Content 也应带 Content-Length（写进 body 前确定长度）。
func TestWriteToContentLengthWithoutRequest(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.bin")
	if err := os.WriteFile(path, []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := rise.Download(path)
	rec := httptest.NewRecorder()
	if err := r.WriteTo(rec); err != nil {
		t.Fatal(err)
	}
	if cl := rec.Header().Get("Content-Length"); cl != "5" {
		t.Fatalf("Content-Length = %q, want 5", cl)
	}
	if got := rec.Body.String(); got != "12345" {
		t.Fatalf("body = %q", got)
	}
	// 写出后文件句柄应被关闭（写出方负责 Close）
	f := r.Content.(*os.File)
	if _, err := f.Stat(); !errors.Is(err, fs.ErrClosed) {
		t.Fatalf("写出后文件句柄应已关闭, err = %v", err)
	}
}
