// Package log 提供分级日志与按日分文件输出。
//
// 对应 ThinkPHP 的 Log::record / Log::error：
//
//	log.Error("db connect failed", "host", host, "err", err)
//
// Logger 是不可变句柄（level + 固定字段），输出端由 core 共享，
// 因此 With(...) 可以安全复制，不会复制锁。
package log

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Level 是日志级别，顺序与 ThinkPHP 一致。
type Level int8

// 级别常量加 Level 前缀：Go 不支持同名常量与函数共存，
// 而 log.Error(...) 这种短名更符合日常书写习惯。
const (
	LevelDebug     Level = iota // 调试细节，生产环境关闭
	LevelInfo                   // 正常业务流程
	LevelNotice                 // 需要留意但不影响运行
	LevelWarning                // 可恢复的异常
	LevelError                  // 请求失败，需要处理
	LevelCritical               // 组件不可用
	LevelAlert                  // 必须立刻介入
	LevelEmergency              // 系统不可用
)

var levelNames = [...]string{"debug", "info", "notice", "warning", "error", "critical", "alert", "emergency"}

// String 返回级别名（debug / info / ...），未知级别返回 "unknown"。
func (l Level) String() string {
	if int(l) < len(levelNames) && l >= 0 {
		return levelNames[l]
	}
	return "unknown"
}

// ParseLevel 把字符串转成级别，未知时返回 Info。
func ParseLevel(s string) Level {
	s = strings.ToLower(strings.TrimSpace(s))
	for i, n := range levelNames {
		if n == s {
			return Level(i)
		}
	}
	return LevelInfo
}

// Options 是 Logger 的构造参数。
type Options struct {
	Level      Level
	Dir        string    // 按日分文件的目录；为空则写 Out
	Out        io.Writer // Dir 为空时的输出目标；为空则用 os.Stdout
	JSON       bool
	TimeFormat string
}

// Logger 是日志句柄：只持有级别与固定字段，输出端由 core 共享。
type Logger struct {
	core   *core
	level  Level
	fields []any
}

type core struct {
	mu       sync.Mutex
	dir      string
	out      io.Writer
	json     bool
	timeFmt  string
	file     *os.File
	fileDate string
}

// New 创建日志器。
func New(o Options) *Logger {
	if o.TimeFormat == "" {
		o.TimeFormat = "2006-01-02 15:04:05.000"
	}
	if o.Out == nil && o.Dir == "" {
		o.Out = os.Stdout
	}
	return &Logger{
		core: &core{
			dir:     o.Dir,
			out:     o.Out,
			json:    o.JSON,
			timeFmt: o.TimeFormat,
		},
		level: o.Level,
	}
}

// Discard 返回丢弃所有输出的日志器，供测试与静默运行使用。
func Discard() *Logger {
	return New(Options{Level: LevelEmergency + 1, Out: io.Discard})
}

// With 返回带固定字段的副本（对应 ThinkPHP 的日志上下文）。
func (l *Logger) With(kv ...any) *Logger {
	cp := &Logger{core: l.core, level: l.level}
	cp.fields = append(append([]any{}, l.fields...), kv...)
	return cp
}

// Debug 记录调试日志。
func (l *Logger) Debug(msg string, kv ...any) { l.Log(LevelDebug, msg, kv...) }

// Info 记录普通日志。
func (l *Logger) Info(msg string, kv ...any) { l.Log(LevelInfo, msg, kv...) }

// Notice 记录通知日志。
func (l *Logger) Notice(msg string, kv ...any) { l.Log(LevelNotice, msg, kv...) }

// Warn 记录警告日志。
func (l *Logger) Warn(msg string, kv ...any) { l.Log(LevelWarning, msg, kv...) }

// Error 记录错误日志。
func (l *Logger) Error(msg string, kv ...any) { l.Log(LevelError, msg, kv...) }

// Critical 记录严重错误。
func (l *Logger) Critical(msg string, kv ...any) { l.Log(LevelCritical, msg, kv...) }

// Log 按级别记录。
func (l *Logger) Log(lv Level, msg string, kv ...any) {
	if lv < l.level {
		return
	}

	now := time.Now()
	all := append(append([]any{}, l.fields...), kv...)

	var line []byte
	if l.core.json {
		line = encodeJSON(now, lv, msg, all)
	} else {
		line = encodeText(l.core.timeFmt, now, lv, msg, all)
	}

	c := l.core
	c.mu.Lock()
	defer c.mu.Unlock()

	w, err := c.writer(now)
	if err != nil {
		fmt.Fprintf(os.Stderr, "log: open file: %v\n", err)
		return
	}
	if _, err := w.Write(line); err != nil {
		fmt.Fprintf(os.Stderr, "log: write: %v\n", err)
	}
}

func encodeText(timeFmt string, now time.Time, lv Level, msg string, kv []any) []byte {
	var b strings.Builder
	b.Grow(96 + len(msg))
	b.WriteString(now.Format(timeFmt))
	b.WriteString(" [")
	b.WriteString(strings.ToUpper(lv.String()))
	b.WriteString("] ")
	b.WriteString(msg)

	for i := 0; i+1 < len(kv); i += 2 {
		b.WriteByte(' ')
		fmt.Fprintf(&b, "%v=%v", kv[i], kv[i+1])
	}
	if len(kv)%2 == 1 {
		fmt.Fprintf(&b, " extra=%v", kv[len(kv)-1])
	}
	b.WriteByte('\n')
	return []byte(b.String())
}

func encodeJSON(now time.Time, lv Level, msg string, kv []any) []byte {
	m := make(map[string]any, 3+len(kv)/2)
	m["time"] = now.Format(time.RFC3339Nano)
	m["level"] = lv.String()
	m["msg"] = msg
	for i := 0; i+1 < len(kv); i += 2 {
		m[fmt.Sprint(kv[i])] = kv[i+1]
	}
	raw, err := json.Marshal(m)
	if err != nil {
		raw = []byte(fmt.Sprintf(`{"level":%q,"msg":%q}`, lv.String(), msg))
	}
	return append(raw, '\n')
}

// writer 返回当前输出目标；配置了 Dir 时按日切换文件。
func (c *core) writer(now time.Time) (io.Writer, error) {
	if c.dir == "" {
		return c.out, nil
	}

	date := now.Format("2006-01-02")
	if c.file != nil && c.fileDate == date {
		return c.file, nil
	}

	if c.file != nil {
		_ = c.file.Close()
		c.file = nil
	}
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(c.dir, date+".log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	c.file = f
	c.fileDate = date
	return f, nil
}

// Close 关闭日志文件。
func (l *Logger) Close() error {
	c := l.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.file != nil {
		err := c.file.Close()
		c.file = nil
		return err
	}
	return nil
}

// ── 默认实例（对应 ThinkPHP 的 Log 门面）──────────────────────────────

var current atomic.Pointer[Logger]

// SetDefault 设置包级函数使用的日志器。
func SetDefault(l *Logger) { current.Store(l) }

// Default 返回默认日志器（未初始化时输出到 stderr，级别 Info）。
func Default() *Logger {
	if l := current.Load(); l != nil {
		return l
	}
	l := New(Options{Level: LevelInfo, Out: os.Stderr})
	current.CompareAndSwap(nil, l)
	return current.Load()
}

// Debug 用默认日志器记录调试日志。
func Debug(msg string, kv ...any) { Default().Debug(msg, kv...) }

// Info 用默认日志器记录普通日志。
func Info(msg string, kv ...any) { Default().Info(msg, kv...) }

// Warn 用默认日志器记录警告。
func Warn(msg string, kv ...any) { Default().Warn(msg, kv...) }

// Error 用默认日志器记录错误。
func Error(msg string, kv ...any) { Default().Error(msg, kv...) }
