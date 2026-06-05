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

// DisableTokenWithSnapshot 把令牌置为 disabled，调用方提供已脱敏的 before/after JSON 快照。
// 路径：PUT /api/token/?status_only=true，body 仅 {id,status}。
func (c *Client) DisableTokenWithSnapshot(ctx context.Context, tokenId int, beforeJSON, afterJSON, reason string) error {
	body := tokenUpdateBody{Id: tokenId, Status: constant.TokenStatusDisabled}
	contextJSON := mustJSON(map[string]any{"reason": reason})
	return c.writeWithAudit(ctx,
		"token", fmt.Sprintf("%d", tokenId), "disable_token",
		"/api/token/?status_only=true",
		beforeJSON, afterJSON, contextJSON, body)
}

// EnableTokenWithSnapshot 把令牌置为 enabled，调用方提供已脱敏的 before/after JSON 快照。
func (c *Client) EnableTokenWithSnapshot(ctx context.Context, tokenId int, beforeJSON, afterJSON, reason string) error {
	body := tokenUpdateBody{Id: tokenId, Status: constant.TokenStatusEnabled}
	contextJSON := mustJSON(map[string]any{"reason": reason})
	return c.writeWithAudit(ctx,
		"token", fmt.Sprintf("%d", tokenId), "enable_token",
		"/api/token/?status_only=true",
		beforeJSON, afterJSON, contextJSON, body)
}

// UpdateTokenQuotaWithSnapshot 修改令牌额度（remain_quota），路径 PUT /api/token/（不走 status_only）。
// 同时显式置 unlimited_quota=false，避免主站把缺省字段当作"无限额度"。
func (c *Client) UpdateTokenQuotaWithSnapshot(ctx context.Context, tokenId int, newQuota int, beforeJSON, afterJSON string) error {
	body := tokenQuotaUpdateBody{Id: tokenId, RemainQuota: newQuota, UnlimitedQuota: false}
	contextJSON := mustJSON(map[string]any{"new_quota": newQuota})
	return c.writeWithAudit(ctx,
		"token", fmt.Sprintf("%d", tokenId), "update_token_quota",
		"/api/token/",
		beforeJSON, afterJSON, contextJSON, body)
}
