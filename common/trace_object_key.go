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

// TraceSessionObjectKey 是会话轨迹对象键的唯一真相源（新格式）。
// 格式：traces/{tokenName}_{tokenID}/{YYYYMM}/session_{sessionID}.jsonl
// 写入侧（cmd/trace-uploader）与查询侧（controller）共用。
func TraceSessionObjectKey(tokenID int, tokenName string, sessionCreatedAt time.Time, sessionID string) string {
	if sessionID == "" {
		sessionID = "unknown"
	}
	sanitized := sanitizeTokenName(tokenName)
	month := sessionCreatedAt.Format("200601") // YYYYMM
	return fmt.Sprintf("%s%s_%d/%s/session_%s.jsonl", TraceObjectRoot, sanitized, tokenID, month, sessionID)
}

// TraceSessionObjectPrefix 是查询侧按 token + session 过滤时用的 ListObjects 前缀（新格式）。
func TraceSessionObjectPrefix(tokenID int, tokenName string, sessionCreatedAt time.Time, sessionID string) string {
	sanitized := sanitizeTokenName(tokenName)
	month := sessionCreatedAt.Format("200601")
	return fmt.Sprintf("%s%s_%d/%s/session_%s", TraceObjectRoot, sanitized, tokenID, month, sessionID)
}

// TraceTokenObjectPrefix 是查询侧按 token 列举全部会话时用的 ListObjects 前缀（新格式）。
func TraceTokenObjectPrefix(tokenID int, tokenName string) string {
	sanitized := sanitizeTokenName(tokenName)
	return fmt.Sprintf("%s%s_%d/", TraceObjectRoot, sanitized, tokenID)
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
