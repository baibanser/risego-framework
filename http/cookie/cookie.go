// Package cookie 提供带签名的 Cookie 读写（对应 ThinkPHP 的 Cookie 门面）。
//
// 为什么默认签名：Cookie 存在客户端，用户随时可以改。未签名的 Cookie
// 等价于「用户可写的输入」——把「是不是 VIP」存在未签名 Cookie 里，
// 就等于把权限控制交给了用户。
//
//	jar := cookie.New(cookie.Options{Secret: []byte(appKey)})
//	jar.Set(w, "theme", "dark", cookie.MaxAge(30*24*time.Hour))
//	v, ok := jar.Get(r, "theme")   // 被改过返回 ok=false
//
// 签名用 HMAC-SHA256：值 + 时间戳 + 签名，改任何一处都会验签失败。
package cookie

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Options 是 Jar 的配置。
type Options struct {
	// Secret 是签名密钥。为空时不做签名（仅适合纯展示型 Cookie）。
	// 生产环境务必从配置/环境变量注入，不要硬编码。
	Secret []byte
	// Path 默认 "/"。
	Path string
	// Domain 默认为空（当前域）。
	Domain string
	// Secure 是否仅 HTTPS 发送。
	Secure bool
	// SameSite 默认 Lax。
	SameSite http.SameSite
	// HTTPOnly 默认 true——JS 读不到的 Cookie 大幅降低 XSS 窃取面。
	HTTPOnly *bool
	// MaxAge 是签名值的最大有效时长。>0 时 verify 会校验签名里的时间戳，
	// 超龄签名判负——防「签名泄露后永久重放」。0 表示不校验（默认，
	// 时效交给浏览器侧的 Cookie MaxAge）。过期重签由调用方负责。
	MaxAge time.Duration
}

// Jar 是一组 Cookie 的读写器。并发安全（无状态）。
type Jar struct {
	opt Options
}

// New 创建 Jar。
func New(opts Options) *Jar {
	if opts.Path == "" {
		opts.Path = "/"
	}
	if opts.SameSite == 0 {
		opts.SameSite = http.SameSiteLaxMode
	}
	return &Jar{opt: opts}
}

// Option 配置单个 Cookie。
type Option func(*http.Cookie)

// MaxAge 设置有效期（超过 0 表示持久化 Cookie）。
func MaxAge(d time.Duration) Option {
	return func(c *http.Cookie) {
		c.MaxAge = int(d.Seconds())
		if c.MaxAge > 0 {
			c.Expires = time.Now().Add(d)
		}
	}
}

// HTTPOnly 覆盖默认的 HttpOnly 设置（例如前端需要读的偏好 Cookie）。
func HTTPOnly(on bool) Option {
	return func(c *http.Cookie) { c.HttpOnly = on }
}

// Secure 覆盖默认的 Secure 设置。
func Secure(on bool) Option {
	return func(c *http.Cookie) { c.Secure = on }
}

// Value 写入一个 Cookie。值会被 URL 编码（避免中文/特殊字符破坏 Cookie 语法）。
func (j *Jar) Value(w http.ResponseWriter, name, value string, opts ...Option) {
	ck := &http.Cookie{
		Name:     name,
		Value:    j.sign(name, value),
		Path:     j.opt.Path,
		Domain:   j.opt.Domain,
		Secure:   j.opt.Secure,
		SameSite: j.opt.SameSite,
		HttpOnly: true,
	}
	if j.opt.HTTPOnly != nil {
		ck.HttpOnly = *j.opt.HTTPOnly
	}
	for _, o := range opts {
		o(ck)
	}
	http.SetCookie(w, ck)
}

// Forever 写入一个 10 年有效的持久 Cookie（对应 TP 的 cookie('name', v, 315360000)）。
func (j *Jar) Forever(w http.ResponseWriter, name, value string, opts ...Option) {
	j.Value(w, name, value, append(opts, MaxAge(10*365*24*time.Hour))...)
}

// Get 读取并验签。
//
// 返回值与是否可信：Cookie 不存在时 ok=false；存在但验签失败时
// ok=false 且 value 为空——调用方不需要（也不应该）自己判断签名。
func (j *Jar) Get(r *http.Request, name string) (string, bool) {
	ck, err := r.Cookie(name)
	if err != nil {
		return "", false
	}
	return j.verify(name, ck.Value)
}

// Delete 删除 Cookie（对应 TP 的 cookie('name', null)）。
func (j *Jar) Delete(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     j.opt.Path,
		Domain:   j.opt.Domain,
		MaxAge:   -1,
		Expires:  time.Unix(1, 0),
		Secure:   j.opt.Secure,
		SameSite: j.opt.SameSite,
		HttpOnly: true,
	})
}

// sign 生成 `base64(value)|timestamp|signature`。
//
// MAC 的输入包含 Cookie 名：签名不绑名的话，低敏 Cookie 的签名值
// 可以原样移植到高敏 Cookie 名上仍然验签通过（签名移植）。
// 时间戳参与签名，Options.MaxAge > 0 时在 verify 里校验时效。
func (j *Jar) sign(name, value string) string {
	encoded := base64.RawURLEncoding.EncodeToString([]byte(value))
	if len(j.opt.Secret) == 0 {
		return encoded // 未配置密钥：不签名
	}
	ts := strconv.FormatInt(time.Now().Unix(), 36)
	payload := name + "|" + encoded + "|" + ts
	return encoded + "|" + ts + "|" + j.mac(payload)
}

// verify 校验并解出原值。
func (j *Jar) verify(name, raw string) (string, bool) {
	if len(j.opt.Secret) == 0 {
		// 未配置密钥：整体视为未签名，直接解 base64
		b, err := base64.RawURLEncoding.DecodeString(raw)
		if err != nil {
			return "", false
		}
		return string(b), true
	}

	parts := strings.Split(raw, "|")
	if len(parts) != 3 {
		return "", false
	}
	payload := name + "|" + parts[0] + "|" + parts[1]
	expected := j.mac(payload)
	// 常量时间比较：普通 == 会在第一个不同字节处返回，
	// 攻击者可以用耗时差异逐字节猜出签名。
	if subtle.ConstantTimeCompare([]byte(expected), []byte(parts[2])) != 1 {
		return "", false
	}

	// 签名时效：ts 是 base36 Unix 秒
	if j.opt.MaxAge > 0 {
		ts, err := strconv.ParseInt(parts[1], 36, 64)
		if err != nil || time.Now().Unix()-ts > int64(j.opt.MaxAge.Seconds()) {
			return "", false
		}
	}

	b, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", false
	}
	return string(b), true
}

func (j *Jar) mac(payload string) string {
	h := hmac.New(sha256.New, j.opt.Secret)
	h.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

// ParseSecret 把配置里的字符串密钥转成字节，并做最小长度检查。
//
// 返回 error 而不是静默使用弱密钥：32 字节（256 位）以下不足以抵抗离线爆破，
// 而这种问题上线后极难发现。
func ParseSecret(s string) ([]byte, error) {
	if s == "" {
		return nil, fmt.Errorf("cookie: secret is empty")
	}
	if len(s) < 32 {
		return nil, fmt.Errorf("cookie: secret must be at least 32 bytes, got %d", len(s))
	}
	return []byte(s), nil
}
