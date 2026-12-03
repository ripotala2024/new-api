package upstream

import (
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
)

// NewTraceFactory 按实时站点配置选择链路日志来源。
// 已配置分析站时绝不回退源站；仅复用站点管理员 SK/UID，嵌入签名密钥不参与鉴权。
func NewTraceFactory(reg *station.Registry, source func(string) Upstream, client *http.Client) func(string) Upstream {
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	// 单独复制客户端，禁止任何重定向（包括同域），避免认证头泄露或绕回源站。
	safeClient := *client
	safeClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return func(id string) Upstream {
		if reg != nil {
			if st, ok := reg.Get(id); ok && st.HasAnalytics() {
				origin, _ := station.NormalizeAnalyticsOrigin(st.AnalyticsURL)
				return NewClient(st.ID, origin.String(), st.SK, st.UID, &safeClient)
			}
		}
		if source == nil {
			return nil
		}
		return source(id)
	}
}
