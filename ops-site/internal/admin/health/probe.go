package health

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// ProbeAdminToken 探测 admin token 是否有效
// 返回 healthy=true 表示 token 有效或状态未知（超时/5xx，保持现状不变）
// 返回 healthy=false 表示 token 确实失效（401/403）
func ProbeAdminToken(ctx context.Context, mainStationURL, token, userID string, timeout time.Duration) (healthy bool, reason string) {
	endpoint := mainStationURL + "/api/user/self"
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return true, fmt.Sprintf("create probe request failed: %v", err)
	}

	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("New-Api-User", userID)

	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		// 网络错误、超时 → unknown，保持现状
		return true, fmt.Sprintf("probe request failed: %v", err)
	}
	defer resp.Body.Close()

	// 401/403 → token 失效
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return false, fmt.Sprintf("startup probe got %d", resp.StatusCode)
	}

	// 5xx → unknown，保持现状
	if resp.StatusCode >= 500 {
		return true, fmt.Sprintf("main station returned %d", resp.StatusCode)
	}

	// 200 → 解析 body 看 success 字段
	body, _ := io.ReadAll(resp.Body)
	var result struct {
		Success bool `json:"success"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return true, fmt.Sprintf("parse response failed: %v", err)
	}

	if !result.Success {
		// success:false 但非 401/403 → 可能是主站内部错误，视为 unknown
		return true, "main station returned success:false"
	}

	return true, ""
}
