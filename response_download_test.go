package rise

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDownload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "report.csv")
	if err := os.WriteFile(path, []byte("id,name\n1,foo\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	r := Download(path)

	rec := httptest.NewRecorder()
	if err := r.WriteTo(rec); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != TypeBin {
		t.Fatalf("Content-Type = %q", got)
	}
	cd := rec.Header().Get("Content-Disposition")
	if cd != `attachment; filename="report.csv"` {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	if !strings.Contains(rec.Body.String(), "1,foo") {
		t.Fatalf("响应体不含文件内容: %q", rec.Body.String())
	}
}

func TestDownloadCustomName(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.csv")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	r := Download(path, "对账单.csv")
	cd := r.Header.Get("Content-Disposition")
	if !strings.HasPrefix(cd, `attachment; filename="download"; filename*=UTF-8''`) {
		t.Fatalf("中文文件名应走 RFC 5987 编码: %q", cd)
	}
	if !strings.Contains(cd, "%E5%AF%B9%E8%B4%A6%E5%8D%95.csv") {
		t.Fatalf("filename* 缺少 UTF-8 编码: %q", cd)
	}

	// ASCII 覆盖名不需要 filename*
	r2 := Download(path, "bill.csv")
	if cd2 := r2.Header.Get("Content-Disposition"); cd2 != `attachment; filename="bill.csv"` {
		t.Fatalf("ASCII 文件名应只用 filename: %q", cd2)
	}
}

func TestDownloadMissing(t *testing.T) {
	r := Download("/no/such/file.bin")
	if r.Status != http.StatusNotFound {
		t.Fatalf("状态码 = %d, want 404", r.Status)
	}
	rec := httptest.NewRecorder()
	if err := r.WriteTo(rec); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rec.Body.String(), "file.bin") {
		t.Fatalf("404 响应应带上文件名: %q", rec.Body.String())
	}
}

func TestDownloadUnsafeASCII(t *testing.T) {
	// 文件名里带引号/反斜杠时，filename 用固定兜底，真名进 filename*
	cd := contentDisposition(`we"ird\name`)
	if strings.Contains(cd, `we"`) || strings.Contains(cd, `\n`) || strings.Count(cd, `"`) != 2 {
		t.Fatalf("filename 必须是安全兜底 download: %q", cd)
	}
	if !strings.Contains(cd, "filename*=UTF-8''we%22ird%5Cname") {
		t.Fatalf("filename* 应保留编码后的真名: %q", cd)
	}
}
