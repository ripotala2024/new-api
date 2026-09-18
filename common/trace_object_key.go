package common

import (
	"fmt"
	"strings"
	"time"
)

// TraceObjectRoot 是所有轨迹对象的根前缀。
const TraceObjectRoot = "traces/"

// sanitizeTokenName 转义令牌名称中的特殊字符，避免 OSS 路径解析错误。
// 转义规则：/ → - | 空格 → _ | : \ ? # → -
// 空串或纯空格 → "unnamed"
func sanitizeTokenName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "unnamed"
	}
	name = strings.ReplaceAll(name, "/", "-")
	name = strings.ReplaceAll(name, " ", "_")
	name = strings.ReplaceAll(name, ":", "-")
	name = strings.ReplaceAll(name, "\\", "-")
	name = strings.ReplaceAll(name, "?", "-")
	name = strings.ReplaceAll(name, "#", "-")
	return name
}

// traceDatePartition 是 token 目录下的日期分层，形如 202609/15（YYYYMM/DD）。
//
// 分到天而不止于月：轨迹按天下载是常规操作，月目录下攒满一整月的会话后，
// 取某一天的文件要先列举整月再逐个挑。多一层日目录让「取某天」退化成
// 列举一个目录，OSS 控制台与 ossutil 也能直接按天定位。
func traceDatePartition(t time.Time) string {
	return t.Format("200601/02")
}

// TraceSessionObjectKey 是会话轨迹对象键的唯一真相源（新格式）。
// 格式：traces/{tokenName}_{tokenID}/{YYYYMM}/{DD}/session_{sessionID}.jsonl
// 写入侧（cmd/trace-uploader）与查询侧（controller）共用。
//
// 日期取自 sessionCreatedAt，即会话在本批记录中的最早时间戳：会话归属于它
// 开始的那一天。长会话跨天后分批上传时，后续批次落进新的日目录，
// 同一 sessionID 因此可能对应多个对象 —— 与此前跨月拆分同理，
// 查询侧不会把它们当重复折叠掉。
func TraceSessionObjectKey(tokenID int, tokenName string, sessionCreatedAt time.Time, sessionID string) string {
	if sessionID == "" {
		sessionID = "unknown"
	}
	sanitized := sanitizeTokenName(tokenName)
	return fmt.Sprintf("%s%s_%d/%s/session_%s.jsonl", TraceObjectRoot, sanitized, tokenID, traceDatePartition(sessionCreatedAt), sessionID)
}

// TraceSessionObjectPrefix 是查询侧按 token + session 过滤时用的 ListObjects 前缀（新格式）。
func TraceSessionObjectPrefix(tokenID int, tokenName string, sessionCreatedAt time.Time, sessionID string) string {
	sanitized := sanitizeTokenName(tokenName)
	return fmt.Sprintf("%s%s_%d/%s/session_%s", TraceObjectRoot, sanitized, tokenID, traceDatePartition(sessionCreatedAt), sessionID)
}

// TraceDayObjectPrefix 是查询侧收敛到某一天的 ListObjects 前缀（新格式）。
// 供按日下载/清理这类只关心单日的场景使用，避免递归整个 token 目录。
func TraceDayObjectPrefix(tokenID int, tokenName string, day time.Time) string {
	sanitized := sanitizeTokenName(tokenName)
	return fmt.Sprintf("%s%s_%d/%s/", TraceObjectRoot, sanitized, tokenID, traceDatePartition(day))
}

// TraceMonthObjectPrefix 是查询侧收敛到某个月的 ListObjects 前缀（新格式）。
// 日目录在月目录之下，因此该前缀同时覆盖该月全部日目录。
func TraceMonthObjectPrefix(tokenID int, tokenName string, month time.Time) string {
	sanitized := sanitizeTokenName(tokenName)
	return fmt.Sprintf("%s%s_%d/%s/", TraceObjectRoot, sanitized, tokenID, month.Format("200601"))
}

// TraceTokenObjectPrefix 是查询侧按 token 列举全部会话时用的 ListObjects 前缀（新格式）。
func TraceTokenObjectPrefix(tokenID int, tokenName string) string {
	sanitized := sanitizeTokenName(tokenName)
	return fmt.Sprintf("%s%s_%d/", TraceObjectRoot, sanitized, tokenID)
}

// TraceSessionObjectKeyMonthly 是月粒度布局的对象键（分日之前的格式）。
// 格式：traces/{tokenName}_{tokenID}/{YYYYMM}/session_{sessionID}.jsonl
//
// 写入侧已不再产出这种键，保留它是因为 OSS 上仍有大量按月落盘的历史对象，
// 查询侧必须继续命中；同时让测试能构造出真实的历史布局。
// TODO(migration): 历史对象重整到日目录后删除此函数与所有调用处
func TraceSessionObjectKeyMonthly(tokenID int, tokenName string, sessionCreatedAt time.Time, sessionID string) string {
	if sessionID == "" {
		sessionID = "unknown"
	}
	sanitized := sanitizeTokenName(tokenName)
	return fmt.Sprintf("%s%s_%d/%s/session_%s.jsonl", TraceObjectRoot, sanitized, tokenID, sessionCreatedAt.Format("200601"), sessionID)
}

// TraceMonthlySessionObjectPrefix 只命中月粒度布局的历史对象，不命中日目录。
//
// 关键在末尾的 "session_"：日目录段是两位数字，绝不以 session_ 开头，
// 因此该前缀能在「查询已收敛到某几天」时单独把同月的历史对象捞回来，
// 而不必把整个月的日目录都拉进列举范围。
// TODO(migration): 历史对象重整到日目录后删除此函数与所有调用处
func TraceMonthlySessionObjectPrefix(tokenID int, tokenName string, month time.Time) string {
	return TraceMonthObjectPrefix(tokenID, tokenName, month) + "session_"
}

// TraceSessionObjectKeyLegacy 是旧路径格式（兼容期使用）。
// TODO(migration): 人工迁移完成后删除此函数与所有调用处
func TraceSessionObjectKeyLegacy(tokenID int, sessionID string) string {
	if sessionID == "" {
		sessionID = "unknown"
	}
	return fmt.Sprintf("%s%d/session_%s.jsonl", TraceObjectRoot, tokenID, sessionID)
}

// TraceTokenObjectPrefixLegacy 是旧前缀格式（兼容期使用）。
// TODO(migration): 人工迁移完成后删除此函数与所有调用处
func TraceTokenObjectPrefixLegacy(tokenID int) string {
	return fmt.Sprintf("%s%d/", TraceObjectRoot, tokenID)
}
