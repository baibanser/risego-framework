package upload

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// 本文件提供「先校验、后保存」的分离接口。
//
// Save 里的 Option（AllowExt / MaxSize）在「保存时才校验」，问题是：
// 一，校验与副作用（写盘）耦合，失败时文件已经部分读出；
// 二，无法在保存前把校验结果反馈给用户（例如表单回显错误）。
//
// Validate 只做检查，不产生任何副作用，两者可以按需组合：
//
//	if err := f.Validate(upload.Extensions(".jpg", ".png"), upload.MaxBytes(2<<20)); err != nil {
//	    return c.Error(err.Error())
//	}
//	path, _ := f.Save("storage/upload", "")

// 校验错误。用具体错误类型区分，方便上层按类型给出不同提示
// （例如「文件太大」与「类型不对」的 UI 处理不同）。
var (
	// ErrTooLarge 文件超过大小限制。
	ErrTooLarge = fmt.Errorf("upload: file too large")
	// ErrBadExtension 扩展名不在白名单。
	ErrBadExtension = fmt.Errorf("upload: extension not allowed")
	// ErrBadMIME 实际内容类型不在白名单。
	ErrBadMIME = fmt.Errorf("upload: content type not allowed")
	// ErrEmptyFile 空文件。
	ErrEmptyFile = fmt.Errorf("upload: empty file")
)

// CheckOption 配置一次校验。
type CheckOption func(*checkRules)

type checkRules struct {
	exts      []string
	mimes     []string
	maxSize   int64
	sniffMIME bool
}

// Extensions 限制允许的扩展名（大小写不敏感，可省略前导点）。
func Extensions(exts ...string) CheckOption {
	return func(r *checkRules) {
		for _, e := range exts {
			e = strings.ToLower(strings.TrimSpace(e))
			if !strings.HasPrefix(e, ".") {
				e = "." + e
			}
			r.exts = append(r.exts, e)
		}
	}
}

// MIMETypes 限制允许的 MIME（基于内容嗅探，不是扩展名）。
//
// 为什么要嗅探：攻击者可以把 shell.php 改名成 shell.jpg 上传。
// 只查扩展名等于没查。嗅探读文件头 512 字节，代价很小。
func MIMETypes(mimes ...string) CheckOption {
	return func(r *checkRules) {
		for _, m := range mimes {
			r.mimes = append(r.mimes, strings.ToLower(strings.TrimSpace(m)))
		}
		r.sniffMIME = true
	}
}

// MaxBytes 限制文件大小（字节）。
func MaxBytes(n int64) CheckOption {
	return func(r *checkRules) { r.maxSize = n }
}

// Validate 校验文件，不产生副作用。
//
// 返回包装过的错误，可用 errors.Is 判断具体原因：
//
//	if errors.Is(err, upload.ErrTooLarge) { ... }
func (f *File) Validate(opts ...CheckOption) error {
	var r checkRules
	for _, fn := range opts {
		fn(&r)
	}

	if f.Size == 0 {
		return ErrEmptyFile
	}
	if r.maxSize > 0 && f.Size > r.maxSize {
		return fmt.Errorf("%w: %s 有 %d 字节，上限 %d", ErrTooLarge, f.Name, f.Size, r.maxSize)
	}

	if len(r.exts) > 0 && !contains(r.exts, f.Ext()) {
		return fmt.Errorf("%w: %s", ErrBadExtension, f.Ext())
	}

	if r.sniffMIME && len(r.mimes) > 0 {
		actual, err := f.sniff()
		if err != nil {
			return err
		}
		if !containsFold(r.mimes, actual) {
			return fmt.Errorf("%w: 扩展名是 %s，实际内容是 %s", ErrBadMIME, f.Ext(), actual)
		}
	}
	return nil
}

// sniff 读取文件头判断真实 MIME。读取位置会重置，不影响后续 Save。
func (f *File) sniff() (string, error) {
	src, err := f.header.Open()
	if err != nil {
		return "", err
	}
	defer src.Close()

	buf := make([]byte, 512)
	n, err := io.ReadFull(src, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return "", err
	}
	return strings.ToLower(http.DetectContentType(buf[:n])), nil
}

// HashName 生成「内容哈希 + 扩展名」的文件名（对应 TP 的 hashName）。
//
// 相比随机名，内容哈希有两个好处：同样的文件只存一份（可去重），
// 并且无法通过文件名反推上传顺序或数量。
func (f *File) HashName() (string, error) {
	src, err := f.header.Open()
	if err != nil {
		return "", err
	}
	defer src.Close()

	h := sha256.New()
	if _, err := io.Copy(h, src); err != nil {
		return "", err
	}
	name := hex.EncodeToString(h.Sum(nil))[:32] // 截断到 32 字符，够用且文件名短
	return name + f.Ext(), nil
}

// 常用 MIME 分组，便于写校验时不用记字符串。

// ImageMIMEs 是常见图片类型。
func ImageMIMEs() []string {
	return []string{"image/jpeg", "image/png", "image/gif", "image/webp"}
}

// DocumentMIMEs 是常见文档类型。
func DocumentMIMEs() []string {
	return []string{
		"application/pdf",
		"application/zip",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		"text/plain",
		"text/csv",
	}
}

// MIMEOf 返回扩展名对应的常见 MIME（仅用于展示，校验请用 MIMETypes 嗅探）。
func MIMEOf(ext string) string {
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".pdf":
		return "application/pdf"
	}
	return "application/octet-stream"
}

func containsFold(list []string, target string) bool {
	for _, v := range list {
		if strings.EqualFold(strings.TrimSpace(v), target) {
			return true
		}
	}
	return false
}

// StampName 生成「时间戳 + 随机 + 扩展名」文件名，适合需要可读顺序的场景。
//
// 随机段不可省：同一秒内两个同扩展名的上传会生成完全相同的名字，
// 而 Save 对显式名字默认覆盖——没有随机段就是静默丢文件。
func (f *File) StampName() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s_%s%s", time.Now().Format("20060102150405"), hex.EncodeToString(b[:]), f.Ext())
}
