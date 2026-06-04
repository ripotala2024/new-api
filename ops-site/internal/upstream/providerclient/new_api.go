package providerclient

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

func (pc *ProviderClient) queryNewAPIBalance(station *opsdb.UpstreamStation) BalanceResult {
	// 1. 从 secret_store 获取 token
	token, err := pc.secretStore.Get(station.UserTokenRef)
	if err != nil {
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeAuth,
				Message: "failed to get token from secret store",
				Wrapped: err,
			},
		}
	}

	// 2. 构造请求
	url := fmt.Sprintf("%s/api/user/self", station.BaseURL)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeNetwork,
				Message: "failed to create request",
				Wrapped: err,
			},
		}
	}
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", token))

	// 3. 发送请求
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeNetwork,
				Message: "request failed",
				Wrapped: err,
			},
		}
	}
	defer resp.Body.Close()

	// 4. 检查状态码
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeAuth,
				Message: fmt.Sprintf("authentication failed: HTTP %d", resp.StatusCode),
			},
		}
	}
	if resp.StatusCode >= 500 {
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeServer,
				Message: fmt.Sprintf("server error: HTTP %d", resp.StatusCode),
			},
		}
	}
	if resp.StatusCode != 200 {
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeNetwork,
				Message: fmt.Sprintf("unexpected status: HTTP %d", resp.StatusCode),
			},
		}
	}

	// 5. 解析响应
	var userResp struct {
		Success bool `json:"success"`
		Data    struct {
			Quota     int64 `json:"quota"`
			UsedQuota int64 `json:"used_quota"`
		} `json:"data"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&userResp); err != nil {
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeServer,
				Message: "failed to parse response",
				Wrapped: err,
			},
		}
	}

	if !userResp.Success {
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeServer,
				Message: "API returned success=false",
			},
		}
	}

	// 6. 单位转换 (new-api 内部单位 500000 = 1 USD)
	quota := float64(userResp.Data.Quota) / 500000.0
	usedQuota := float64(userResp.Data.UsedQuota) / 500000.0

	return BalanceResult{
		Quota:     quota,
		UsedQuota: usedQuota,
		Balance:   quota - usedQuota,
		Currency:  "USD",
		Source:    "new-api",
	}
}
