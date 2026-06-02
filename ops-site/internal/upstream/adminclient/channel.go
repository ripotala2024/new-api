package adminclient

import (
	"context"
	"encoding/json"
	"fmt"
)

// 主站 channel status 枚举（与 common/constants.go 保持一致）
const (
	channelStatusEnabled          = 1
	channelStatusManuallyDisabled = 2
)

type channelUpdateBody struct {
	Id     int `json:"id"`
	Status int `json:"status"`
}

// DisableChannel 把指定渠道置为手动禁用（status=2）
//   - 路径：PUT /api/channel/  body: {"id":<id>, "status":2}
//   - 失败语义：401 → ErrAdminTokenInvalid；5xx → ErrAdminAPIServerError；
//     主站 success=false → *APIError；audit 失败 → 直接返回不调主站
func (c *Client) DisableChannel(ctx context.Context, channelId int, reason string) error {
	body := channelUpdateBody{Id: channelId, Status: channelStatusManuallyDisabled}
	contextJSON := mustJSON(map[string]any{"reason": reason})
	return c.writeWithAudit(ctx,
		"channel", fmt.Sprintf("%d", channelId), "disable_channel", "/api/channel/",
		mustJSON(map[string]any{"status": "unknown"}),
		mustJSON(map[string]any{"status": channelStatusManuallyDisabled}),
		contextJSON, body)
}

// RestoreChannel 把指定渠道恢复为启用（status=1）
func (c *Client) RestoreChannel(ctx context.Context, channelId int, reason string) error {
	body := channelUpdateBody{Id: channelId, Status: channelStatusEnabled}
	contextJSON := mustJSON(map[string]any{"reason": reason})
	return c.writeWithAudit(ctx,
		"channel", fmt.Sprintf("%d", channelId), "restore_channel", "/api/channel/",
		mustJSON(map[string]any{"status": "unknown"}),
		mustJSON(map[string]any{"status": channelStatusEnabled}),
		contextJSON, body)
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
