// Package token 提供 CSRF 令牌的核心原语：生成、比较、字段名。
//
// 放在 internal 而不是 http/csrf：令牌在两处被使用——csrf 中间件
// （防护）与 Context（视图注入、验证器接线）。前者 import rise 框架
// 根包，后者是根包自己；如果核心逻辑放在 csrf 里，根包就得反向
// import csrf，形成循环。internal 保证这套 API 不外泄成第二入口。
package token

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
)

// FieldName 是 CSRF 令牌的表单字段名，同时也是会话存储键名。
//
// 两处共用一个名字（TP 默认值）：模板输出什么、验证就读什么，
// 不会出现「存的名字和取的名字不一致」。
const FieldName = "__token__"

// Generate 生成 128 位随机令牌（hex 编码，32 字符）。
//
// 用 crypto/rand 而不是 math/rand：令牌的可预测性就是漏洞本身。
// 熵源不可用时 panic 而不是降级——继续运行等于发放可预测的令牌，
// 安全上宁可拒绝服务。
func Generate() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("token: 熵源不可用: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// Equal 常量时间比较两个令牌，防时序侧信道。
//
// 任何一侧为空直接判负：没有基准值就无法证明请求可信，
// 「没有令牌」和「令牌错了」在安全语义上是一回事。
func Equal(expected, got string) bool {
	if expected == "" || got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(got)) == 1
}
