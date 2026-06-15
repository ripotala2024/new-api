package adminclient

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
)

// writeWithAudit 实现写主站的 audit-pending → call → audit-success/failure 三联（铁律 4）
//   - audit pending 失败 → 直接返回（不调主站；保证审计未落库则动作不发生）
//   - 调用失败 → 写 audit failure（best-effort）+ 返回原错误
//   - 调用成功 → 写 audit success（best-effort）+ 返回 nil
//
// 注：pending 用原 ctx（失败需中断）；success/failure 用 context.WithoutCancel(ctx)
// 防止用户取消导致 audit_log 留下永久孤儿 pending 行（C3）。
func (c *Client) writeWithAudit(
	ctx context.Context,
	objectType, objectId, action, path string,
	beforeJSON, afterJSON, contextJSON string,
	body any,
) error {
	actor := actorFromCtx(ctx)
	if actor == "ops-site:unknown" {
		log.Printf("[adminclient] WARNING: actor missing in ctx for %s %s; falling back to 'ops-site:unknown'", action, objectId)
	}

	pendingCtx := mergeContextJSON(contextJSON, "pending")
	if err := c.auditor.Write(ctx, actor, action+".pending", objectType, objectId, beforeJSON, afterJSON, pendingCtx); err != nil {
		return fmt.Errorf("audit pending failed: %w", err)
	}

	_, callErr := c.putJSON(ctx, path, body)

	if callErr != nil {
		auditCtx := context.WithoutCancel(ctx)
		failCtx := mergeContextJSON(contextJSON, "failure: "+callErr.Error())
		if auditErr := c.auditor.Write(auditCtx, actor, action+".failure", objectType, objectId, beforeJSON, afterJSON, failCtx); auditErr != nil {
			log.Printf("[adminclient] WARNING: audit failure write failed: %v (original: %v)", auditErr, callErr)
		}
		return callErr
	}

	auditCtx := context.WithoutCancel(ctx)
	successCtx := mergeContextJSON(contextJSON, "success")
	if auditErr := c.auditor.Write(auditCtx, actor, action+".success", objectType, objectId, beforeJSON, afterJSON, successCtx); auditErr != nil {
		log.Printf("[adminclient] WARNING: audit success write failed: %v", auditErr)
	}
	return nil
}

func mergeContextJSON(base, status string) string {
	merged := map[string]any{"status": status}
	if base != "" {
		var raw map[string]any
		if err := json.Unmarshal([]byte(base), &raw); err == nil {
			for k, v := range raw {
				merged[k] = v
			}
		} else {
			merged["context"] = base
		}
	}
	out, _ := json.Marshal(merged)
	return string(out)
}
