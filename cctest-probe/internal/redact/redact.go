// Package redact 抹掉文本里的凭据。
//
// 独立成包是因为两个互不依赖的包都要用它：httpapi 脱敏对外响应，
// availability 脱敏探针错因入库前的文本。让 availability 去 import
// httpapi 会成环（httpapi 要 import availability 拿状态机），而复制一份
// 正则意味着将来加一种凭据前缀时漏改一处就泄漏。
package redact

import "regexp"

// credentialRe 匹配 sk-xxx / cct-xxx 形式的凭据。
//
// 长度下界取 6 而非更长：这个函数的职责是宁可多抹也不漏。真实凭据长达数十
// 字符，但错误报文里可能出现截断形式，而把一个短串误抹成 [已脱敏] 的代价
// 远小于把真凭据渲染到页面上。
var credentialRe = regexp.MustCompile(`\b(sk|cct)-[A-Za-z0-9_\-]{6,}`)

// Credentials 抹掉文本里的 sk / cct- 凭据，保留其余内容。
func Credentials(s string) string {
	return credentialRe.ReplaceAllString(s, "[已脱敏]")
}
