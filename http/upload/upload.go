// Package upload 处理文件上传（对应 ThinkPHP 的 file 上传与 move()）。
//
//	f, err := c.File("avatar")
//	if err != nil { return nil, rise.Abort(422, err.Error()) }
//
//	path, err := f.Save("storage/avatar", "", upload.AllowExt(".jpg", ".png"), upload.MaxSize(2<<20))
package upload

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// DefaultMaxMemory 是解析 multipart 时驻留内存的上限，超出部分落临时文件。
const DefaultMaxMemory = 8 << 20 // 8MB

// File 是一个上传的文件。
type File struct {
	Field  string // 表单字段名
	Name   string // 客户端文件名（已去掉路径部分）
	Size   int64
	header *multipart.FileHeader
}

// ErrNoFile 表示该字段没有文件。
var ErrNoFile = errors.New("upload: no file in field")

// ParseFrom 从请求里取出指定字段的文件。
func ParseFrom(r *http.Request, field string, maxMemory int64) (*File, error) {
	if maxMemory <= 0 {
		maxMemory = DefaultMaxMemory
	}
	if err := r.ParseMultipartForm(maxMemory); err != nil {
		return nil, fmt.Errorf("upload: parse form: %w", err)
	}

	file, header, err := r.FormFile(field)
	if err != nil {
		if errors.Is(err, http.ErrMissingFile) {
			return nil, ErrNoFile
		}
		return nil, err
	}
	_ = file.Close()

	return &File{
		Field:  field,
		Name:   sanitize(header.Filename),
		Size:   header.Size,
		header: header,
	}, nil
}

// Ext 返回小写扩展名（含点）。
func (f *File) Ext() string {
	return strings.ToLower(filepath.Ext(f.Name))
}

// Open 打开文件流，调用方负责关闭。
func (f *File) Open() (multipart.File, error) {
	return f.header.Open()
}

// Option 是 Save 的可选约束。
type Option func(*saveOptions)

type saveOptions struct {
	allowExt    []string
	maxSize     int64
	noOverwrite bool
}

// AllowExt 限制允许的扩展名，如 ".jpg", ".png"。
func AllowExt(exts ...string) Option {
	return func(o *saveOptions) {
		for _, e := range exts {
			o.allowExt = append(o.allowExt, strings.ToLower(e))
		}
	}
}

// MaxSize 限制文件大小（字节）。
func MaxSize(n int64) Option {
	return func(o *saveOptions) { o.maxSize = n }
}

// NoOverwrite 让 Save 在目标文件已存在时返回错误，而不是静默覆盖。
//
// 只对显式指定 name 的调用有意义——随机文件名本就不会重名。适用于
// 「同名即视为冲突」的场景（例如用户上传附件名作为存储名）。
func NoOverwrite() Option {
	return func(o *saveOptions) { o.noOverwrite = true }
}

// Save 把文件写入 dir，返回最终路径。
//
// name 为空时生成随机文件名（保留原扩展名），避免覆盖与路径注入；
// name 非空时默认覆盖同名文件，需要拒绝覆盖请传 NoOverwrite()。
func (f *File) Save(dir, name string, opts ...Option) (string, error) {
	var o saveOptions
	for _, fn := range opts {
		fn(&o)
	}

	if o.maxSize > 0 && f.Size > o.maxSize {
		return "", fmt.Errorf("upload: %s 超过大小限制 %d 字节", f.Name, o.maxSize)
	}
	if len(o.allowExt) > 0 && !contains(o.allowExt, f.Ext()) {
		return "", fmt.Errorf("upload: 不支持的文件类型 %s", f.Ext())
	}

	if name == "" {
		name = randomName() + f.Ext()
	} else {
		// 即便是调用方给的名字，也要去掉路径部分
		name = filepath.Base(name)
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}

	dst := filepath.Join(dir, name)
	src, err := f.header.Open()
	if err != nil {
		return "", err
	}
	defer src.Close()

	flag := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if o.noOverwrite {
		// O_EXCL 让「存在判断 + 创建」在文件系统层原子完成，
		// 避免先 Stat 再 Open 的竞态窗口。
		flag = os.O_CREATE | os.O_WRONLY | os.O_EXCL
	}
	out, err := os.OpenFile(dst, flag, 0o644)
	if err != nil {
		if o.noOverwrite && errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("upload: 目标文件已存在: %s", dst)
		}
		return "", err
	}
	defer out.Close()

	if _, err := io.Copy(out, src); err != nil {
		_ = os.Remove(dst) // 写失败不留半个文件
		return "", err
	}
	return dst, nil
}

// sanitize 只保留文件名部分，去掉任何目录成分与空字节。
func sanitize(name string) string {
	name = strings.ReplaceAll(name, "\x00", "")
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	name = strings.TrimSpace(name)
	if name == "." || name == "/" || name == "" {
		return "unnamed"
	}
	return name
}

func randomName() string {
	var b [8]byte
	// crypto/rand.Read 自 Go 1.24 起不返回错误（失败直接 panic），故忽略返回。
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
