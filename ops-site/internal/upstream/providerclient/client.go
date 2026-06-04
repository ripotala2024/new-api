package providerclient

import (
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

// SecretStore 接口定义
type SecretStore interface {
	Get(key string) (string, error)
}

// ProviderClient 余额查询客户端
type ProviderClient struct {
	secretStore SecretStore
	httpClient  *http.Client // 复用连接，避免每次请求重建 Transport
}

// NewProviderClient 创建新的 ProviderClient
func NewProviderClient(secretStore SecretStore) *ProviderClient {
	return &ProviderClient{
		secretStore: secretStore,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
			Transport: &http.Transport{
				MaxIdleConns:        100,
				MaxIdleConnsPerHost: 10,
				IdleConnTimeout:     90 * time.Second,
			},
		},
	}
}

// QueryBalance 按站点类型路由到对应的查询实现
func (pc *ProviderClient) QueryBalance(station *opsdb.UpstreamStation) BalanceResult {
	switch station.Type {
	case "new-api":
		return pc.queryNewAPIBalance(station)
	case "sub2api":
		return BalanceResult{Source: "unsupported"}
	case "custom":
		return BalanceResult{Source: "unsupported"}
	default:
		return BalanceResult{Source: "unsupported"}
	}
}
