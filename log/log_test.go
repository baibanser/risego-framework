package log_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego-framework/log"
)

func TestTextFormatAndLevelFilter(t *testing.T) {
	var buf bytes.Buffer
	l := log.New(log.Options{Level: log.LevelWarning, Out: &buf})

	l.Debug("should be dropped")
	l.Info("should be dropped too")
	l.Warn("disk almost full", "pct", 91)

	out := buf.String()
	if strings.Contains(out, "dropped") {
		t.Fatalf("低级别日志未被过滤: %s", out)
	}
	if !strings.Contains(out, "[WARNING] disk almost full pct=91") {
		t.Fatalf("文本格式不符: %s", out)
	}
}

func TestJSONFormat(t *testing.T) {
	var buf bytes.Buffer
	l := log.New(log.Options{Level: log.LevelDebug, Out: &buf, JSON: true})

	l.Error("boom", "code", 500)

	var m map[string]any
	if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
		t.Fatalf("JSON 非法: %v (%s)", err, buf.String())
	}
	if m["level"] != "error" || m["msg"] != "boom" {
		t.Fatalf("字段不符: %v", m)
	}
	if m["code"] != float64(500) {
		t.Fatalf("附加字段丢失: %v", m)
	}
}

// With 返回副本，字段互不影响，且不复制锁。
func TestWithIsolation(t *testing.T) {
	var buf bytes.Buffer
	base := log.New(log.Options{Level: log.LevelInfo, Out: &buf})

	a := base.With("req", "r1")
	b := base.With("req", "r2")

	a.Info("from a")
	b.Info("from b")

	out := buf.String()
	if !strings.Contains(out, "from a req=r1") || !strings.Contains(out, "from b req=r2") {
		t.Fatalf("With 字段串味: %s", out)
	}
}

// 配置 Dir 时按日分文件。
func TestDailyFile(t *testing.T) {
	dir := t.TempDir()
	l := log.New(log.Options{Level: log.LevelInfo, Dir: dir})
	defer l.Close()

	l.Info("hello file")

	name := filepath.Join(dir, time.Now().Format("2006-01-02")+".log")
	raw, err := os.ReadFile(name)
	if err != nil {
		t.Fatalf("日志文件未生成: %v", err)
	}
	if !strings.Contains(string(raw), "hello file") {
		t.Fatalf("文件内容不符: %s", raw)
	}
}

func TestParseLevel(t *testing.T) {
	cases := map[string]log.Level{
		"debug":    log.LevelDebug,
		"INFO":     log.LevelInfo,
		" Warning": log.LevelWarning,
		"bogus":    log.LevelInfo,
	}
	for in, want := range cases {
		if got := log.ParseLevel(in); got != want {
			t.Fatalf("ParseLevel(%q) want %v got %v", in, want, got)
		}
	}
}
