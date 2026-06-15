package audit

import "context"

// Auditor 是 ops-site 审计写入接口；所有写主站 / 写 secret_store / 写 alert_history
// 的动作都必须经此通道（铁律 4：audit 失败 = 整体失败）
type Auditor interface {
	Write(ctx context.Context, actor, action, objectType, objectId, beforeJSON, afterJSON, contextJSON string) error
}
