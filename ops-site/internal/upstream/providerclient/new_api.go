package providerclient

import (
	"fmt"
	"io"
	"net/http"

	common "github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

// maxResponseBodySize 限制上游响应体大小，防止内存耗尽
const maxResponseBodySize = 1 << 20 // 1MB

// maxRawQuota new-api 内部单位上限：1e9 USD × 500000 = 5e14
const maxRawQuota = 5e14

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

	// 3. 发送请求（复用 httpClient，避免每次重建 Transport）
	resp, err := pc.httpClient.Do(req)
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

	// 4. 按状态码分类错误
	switch {
	case resp.StatusCode == 401 || resp.StatusCode == 403:
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeAuth,
				Message: fmt.Sprintf("authentication failed: HTTP %d", resp.StatusCode),
			},
		}
	case resp.StatusCode == 404:
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeNotFound,
				Message: fmt.Sprintf("resource not found: HTTP %d", resp.StatusCode),
			},
		}
	case resp.StatusCode == 429:
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeRateLimit,
				Message: "upstream rate limit exceeded: HTTP 429",
			},
		}
	case resp.StatusCode >= 500:
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeServer,
				Message: fmt.Sprintf("server error: HTTP %d", resp.StatusCode),
			},
		}
	case resp.StatusCode != 200:
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeNetwork,
				Message: fmt.Sprintf("unexpected status: HTTP %d", resp.StatusCode),
			},
		}
	}

	// 5. 读取并解析响应（B2: 限制 1MB 防止内存耗尽）
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodySize))
	if err != nil {
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeServer,
				Message: "failed to read response body",
				Wrapped: err,
			},
		}
	}

	var userResp struct {
		Success bool `json:"success"`
		Data    struct {
			Quota     int64 `json:"quota"`
			UsedQuota int64 `json:"used_quota"`
		} `json:"data"`
	}

	// B4: 使用项目统一 JSON 工具（CLAUDE.md Rule 1）
	if err := common.Unmarshal(body, &userResp); err != nil {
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

	// C1: 校验上游响应数值范围，防止异常数据写入 DB
	rawQuota := userResp.Data.Quota
	rawUsedQuota := userResp.Data.UsedQuota
	if rawQuota < 0 || rawUsedQuota < 0 {
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeServer,
				Message: fmt.Sprintf("invalid response: negative value (quota=%d, used_quota=%d)", rawQuota, rawUsedQuota),
			},
		}
	}
	if rawUsedQuota > rawQuota {
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeServer,
				Message: fmt.Sprintf("invalid response: used_quota (%d) > quota (%d)", rawUsedQuota, rawQuota),
			},
		}
	}
	if rawQuota > maxRawQuota {
		return BalanceResult{
			Error: &BalanceError{
				Type:    ErrorTypeServer,
				Message: fmt.Sprintf("invalid response: quota (%d) exceeds maximum allowed value", rawQuota),
			},
		}
	}

	// 6. 单位转换 (new-api 内部单位 500000 = 1 USD)
	quota := float64(rawQuota) / 500000.0
	usedQuota := float64(rawUsedQuota) / 500000.0

	return BalanceResult{
		Quota:     quota,
		UsedQuota: usedQuota,
		Balance:   quota - usedQuota,
		Currency:  "USD",
		Source:    "new-api",
	}
}
