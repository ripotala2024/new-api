package common

import "fmt"

// TraceObjectRoot 是所有轨迹对象的根前缀。
const TraceObjectRoot = "traces/"

// TraceSessionObjectKey 是会话轨迹对象键的唯一真相源。
// 写入侧（cmd/trace-uploader）与查询侧（controller）共用本文件，
// 避免键格式在两个包里各写一份而漂移。
// session_id 缺失时落到 unknown：丢数据比路径难看更糟。
func TraceSessionObjectKey(tokenID int, sessionID string) string {
	if sessionID == "" {
		sessionID = "unknown"
	}
	return fmt.Sprintf("%s%d/session_%s.jsonl", TraceObjectRoot, tokenID, sessionID)
}

// TraceSessionObjectPrefix 是查询侧按 token + session 过滤时用的 ListObjects 前缀。
//
// 这里故意独立拼接，而不是从 TraceSessionObjectKey 截掉扩展名：一旦派生，
// 「前缀能命中写入侧的键」这个跨侧契约就恒成立，对应的契约测试也随之失去意义。
// 两者相符由 controller.TestBuildOSSPrefixMatchesUploaderKey 锁住。
func TraceSessionObjectPrefix(tokenID int, sessionID string) string {
	return fmt.Sprintf("%s%d/session_%s", TraceObjectRoot, tokenID, sessionID)
}

// TraceTokenObjectPrefix 是查询侧按 token 列举全部会话时用的 ListObjects 前缀。
func TraceTokenObjectPrefix(tokenID int) string {
	return fmt.Sprintf("%s%d/", TraceObjectRoot, tokenID)
}
