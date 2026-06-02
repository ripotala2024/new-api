package adminclient

import (
	"context"
	"fmt"
)

const (
	tokenStatusEnabled  = 1
	tokenStatusDisabled = 2
)

type tokenUpdateBody struct {
	Id     int `json:"id"`
	Status int `json:"status"`
}

// DisableToken 把指定 token 置为禁用（status=2），路径 PUT /api/token/?status_only=true
func (c *Client) DisableToken(ctx context.Context, tokenId int, reason string) error {
	body := tokenUpdateBody{Id: tokenId, Status: tokenStatusDisabled}
	contextJSON := mustJSON(map[string]any{"reason": reason})
	return c.writeWithAudit(ctx,
		"token", fmt.Sprintf("%d", tokenId), "disable_token", "/api/token/?status_only=true",
		mustJSON(map[string]any{"status": "unknown"}),
		mustJSON(map[string]any{"status": tokenStatusDisabled}),
		contextJSON, body)
}
