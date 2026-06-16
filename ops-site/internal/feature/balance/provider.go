package balance

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const (
	quotaPerUnit         = 500000.0 // new-api 内部单位：500000 = 1 USD
	maxRawQuota          = 5e14     // 1e9 USD × 500000，防异常数据
	maxResponseBodySize  = 1 << 20  // 1MB，防内存耗尽
	balanceQueryEndpoint = "/api/user/self"
)

// QueryBalance 直连被监控站查余额（USD）。对照 _legacy providerclient.new_api：
// GET {baseURL}/api/user/self, Bearer {sk}, data.quota/used_quota（内部单位），
// 余额 = (quota - used_quota) / 500000。校验：success、负值、used>quota、超上限。
func QueryBalance(ctx context.Context, baseURL, sk string) (float64, error) {
	url := strings.TrimRight(baseURL, "/") + balanceQueryEndpoint
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+sk)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("upstream status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodySize))
	if err != nil {
		return 0, fmt.Errorf("read body: %w", err)
	}
	var userResp struct {
		Success bool `json:"success"`
		Data    struct {
			Quota     int64 `json:"quota"`
			UsedQuota int64 `json:"used_quota"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &userResp); err != nil {
		return 0, fmt.Errorf("parse response: %w", err)
	}
	if !userResp.Success {
		return 0, fmt.Errorf("upstream returned success=false")
	}
	rawQuota, rawUsed := userResp.Data.Quota, userResp.Data.UsedQuota
	if rawQuota < 0 || rawUsed < 0 {
		return 0, fmt.Errorf("invalid response: negative value (quota=%d, used=%d)", rawQuota, rawUsed)
	}
	if rawUsed > rawQuota {
		return 0, fmt.Errorf("invalid response: used (%d) > quota (%d)", rawUsed, rawQuota)
	}
	if float64(rawQuota) > maxRawQuota {
		return 0, fmt.Errorf("invalid response: quota (%d) exceeds max", rawQuota)
	}
	return (float64(rawQuota) - float64(rawUsed)) / quotaPerUnit, nil
}
