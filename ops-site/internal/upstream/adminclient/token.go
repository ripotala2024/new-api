package adminclient

import (
	"context"
	"fmt"

	"github.com/QuantumNous/new-api/ops-site/internal/constant"
)

type tokenUpdateBody struct {
	Id     int `json:"id"`
	Status int `json:"status"`
}

// tokenQuotaUpdateBody 对应主站 PUT /api/token/ 的 body 结构（不走 status_only）
type tokenQuotaUpdateBody struct {
	Id             int  `json:"id"`
	RemainQuota    int  `json:"remain_quota"`
	UnlimitedQuota bool `json:"unlimited_quota"`
}

// DisableToken 兼容旧调用方：内部转交 DisableTokenWithSnapshot 并使用占位 before/after。
// 新业务请用 DisableTokenWithSnapshot 提供真实快照（铁律 4：审计可追溯）。
func (c *Client) DisableToken(ctx context.Context, tokenId int, reason string) error {
	return c.DisableTokenWithSnapshot(ctx, tokenId,
		`{"status":"unknown"}`,
		fmt.Sprintf(`{"status":%d}`, constant.TokenStatusDisabled),
		reason)
}

// tokenWriteAction 是 token 写动作的统一模板：拼 audit context、调 writeWithAudit。
// path / body / action 由调用方决定，before/after JSON 也由调用方提供（已脱敏）。
func (c *Client) tokenWriteAction(ctx context.Context, tokenId int, action, path string, body any, beforeJSON, afterJSON string, contextMap map[string]any) error {
	contextJSON := mustJSON(contextMap)
	return c.writeWithAudit(ctx,
		"token", fmt.Sprintf("%d", tokenId), action,
		path,
		beforeJSON, afterJSON, contextJSON, body)
}

// DisableTokenWithSnapshot 把令牌置为 disabled，调用方提供已脱敏的 before/after JSON 快照。
// 路径：PUT /api/token/?status_only=true，body 仅 {id,status}。
func (c *Client) DisableTokenWithSnapshot(ctx context.Context, tokenId int, beforeJSON, afterJSON, reason string) error {
	body := tokenUpdateBody{Id: tokenId, Status: constant.TokenStatusDisabled}
	return c.tokenWriteAction(ctx, tokenId, "disable_token", "/api/token/?status_only=true", body, beforeJSON, afterJSON, map[string]any{"reason": reason})
}

// EnableTokenWithSnapshot 把令牌置为 enabled，调用方提供已脱敏的 before/after JSON 快照。
func (c *Client) EnableTokenWithSnapshot(ctx context.Context, tokenId int, beforeJSON, afterJSON, reason string) error {
	body := tokenUpdateBody{Id: tokenId, Status: constant.TokenStatusEnabled}
	return c.tokenWriteAction(ctx, tokenId, "enable_token", "/api/token/?status_only=true", body, beforeJSON, afterJSON, map[string]any{"reason": reason})
}

// UpdateTokenQuotaWithSnapshot 修改令牌额度（remain_quota），路径 PUT /api/token/（不走 status_only）。
// 同时显式置 unlimited_quota=false，避免主站把缺省字段当作"无限额度"。
func (c *Client) UpdateTokenQuotaWithSnapshot(ctx context.Context, tokenId int, newQuota int, beforeJSON, afterJSON string) error {
	body := tokenQuotaUpdateBody{Id: tokenId, RemainQuota: newQuota, UnlimitedQuota: false}
	return c.tokenWriteAction(ctx, tokenId, "update_token_quota", "/api/token/", body, beforeJSON, afterJSON, map[string]any{"new_quota": newQuota})
}
