package errmon

// 报错文案的归一化：把一条报错内容压成「错误特征」，作为合并键的一部分。
//
// 目标是让同一种故障的多次发生落到同一个特征上，不同性质的故障分开。
// 难点全在于原文里混着每次调用都不同的碎片（请求 ID、会话 ID、金额、
// 耗时），逐字比对会让同一种错误散成上百条；而完全不看文案又会把
// 「上游挂了」和「参数写错了」合成一条。

import (
	"crypto/sha1"
	"encoding/hex"
	"regexp"
	"strings"
)

// 可变片段的匹配规则，按顺序应用。每条都针对实测数据里出现过的形态：
// 顺序有讲究——先剥结构化的括号段（内含 ID），再兜底替换裸 ID 与数字，
// 否则裸数字规则会先把括号内的 ID 打成 _N_，让括号段规则匹配不到。
var sigRules = []struct {
	re   *regexp.Regexp
	repl string
}{
	// (request id: xxx)：上游给每次调用的单号，同一错误每条都不同。
	// 一条报错里可能出现多次（实测有嵌两层的）。
	{regexp.MustCompile(`(?i)\(\s*request\s*id:[^)]*\)`), ""},
	// (cch_session_id: sess_xxx)：调度器会话号，按会话变化。
	{regexp.MustCompile(`(?i)\(\s*cch_session_id:[^)]*\)`), ""},
	// RequestID: <uuid 或十六进制>，AWS Bedrock 的形态，不带括号。
	{regexp.MustCompile(`(?i)RequestID:\s*[0-9a-f-]+`), "RequestID:_"},
	// 裸 UUID。
	{regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`), "_UUID_"},
	// 金额：user quota / need quota 里的 $12.34，按用户余额变化。
	{regexp.MustCompile(`[$＄]\s*[\d.]+`), "_AMT_"},
	// 长数字流水号（14 位以上，可能带尾随字母），如 20260817092020460764…。
	{regexp.MustCompile(`\b\d{14,}[0-9a-zA-Z]*\b`), "_ID_"},
	// 其余数字：模型名里的版本号、耗时、重试次数等。
	// 放最后，前面的规则已把该保留的结构处理完。
	{regexp.MustCompile(`\d+`), "_N_"},
}

var spaceRe = regexp.MustCompile(`\s+`)

// sigMaxLen 是参与特征的文案上限。超长部分截掉再哈希：上游偶尔会把整个
// HTTP 响应体塞进 content，全量参与会让相同错误因尾部细微差异而分裂。
//
// 取 500 而非更短：实测 Bedrock 的报错前 200 字节完全相同，真正的区分点
// （ValidationException 后面的具体原因，如 context_management 与 thinking
// blocks 两类）出现在 200 字节之后。上限太紧会把不同问题误合成一条。
const sigMaxLen = 500

// errSignature 把报错内容压成稳定的短特征，供合并键使用。
//
// 返回值是 12 位十六进制哈希而非归一化后的文案：合并键要进 SQL 索引并
// 参与唯一约束，长度不可控的文案（可能含引号、竖线，正是分隔符）会让键
// 本身变脆；哈希定长且只含十六进制字符。
//
// 空内容返回空串——让「无报错文案」自成一类，而不是与任意内容混同。
func errSignature(content string) string {
	norm := normalizeErr(content)
	if norm == "" {
		return ""
	}
	sum := sha1.Sum([]byte(norm))
	return hex.EncodeToString(sum[:])[:12]
}

// normalizeErr 剥掉报错文案里每次调用都变的部分，返回可读的归一化文案。
// 单独导出（包内）供测试断言与迁移复用——出问题时能直接看到归一化结果，
// 而不是只有一串哈希。
func normalizeErr(content string) string {
	s := strings.TrimSpace(content)
	if s == "" {
		return ""
	}
	for _, r := range sigRules {
		s = r.re.ReplaceAllString(s, r.repl)
	}
	// 规则替换会留下多余空白（剥掉括号段后尤其明显），压成单空格。
	s = strings.TrimSpace(spaceRe.ReplaceAllString(s, " "))
	if len(s) > sigMaxLen {
		// 按字节截断可能切碎中文字符的多字节序列。特征只用于比对不用于展示，
		// 切碎本身不影响正确性，但会让相同错误因截断位置不同而分裂，
		// 故退到最近的字符边界。
		s = safeTruncate(s, sigMaxLen)
	}
	return s
}

// safeTruncate 在不超过 max 字节的前提下截到完整的 UTF-8 字符边界。
func safeTruncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	// 从 max 处向前找首个字符起始字节（非 0b10xxxxxx 的续接字节）。
	for i := max; i > 0; i-- {
		if s[i]&0xC0 != 0x80 {
			return s[:i]
		}
	}
	return ""
}
