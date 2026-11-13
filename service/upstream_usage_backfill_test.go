package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackfillUpstreamUsageAfterDisconnect(t *testing.T) {
	previousClient, previousWaits := httpClient, upstreamUsageBackfillWaits
	httpClient = &http.Client{Timeout: time.Second}
	upstreamUsageBackfillWaits = []time.Duration{0, 0}
	t.Cleanup(func() { httpClient, upstreamUsageBackfillWaits = previousClient, previousWaits })
	for _, input := range []int{96, 0} {
		for _, estimated := range []bool{false, true} {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, upstreamUsagePath, r.URL.Path)
				assert.Equal(t, "req-upstream", r.URL.Query().Get("request_id"))
				assert.Equal(t, "Bearer test-key", r.Header.Get("Authorization"))
				calls++
				if calls == 1 {
					_, _ = w.Write([]byte(`{"success":false,"message":"usage not found"}`))
					return
				}
				data, err := common.Marshal(upstreamUsageResponse{Success: true, Data: upstreamUsageData{
					PromptTokens: input, CompletionTokens: 16, CacheReadTokens: 896854,
					CacheCreationTokens: 655, CacheCreationTokens5m: 655,
					UsageSemantic: "anthropic", LocalCountTokens: estimated,
				}})
				require.NoError(t, err)
				_, _ = w.Write(data)
			}))
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(ctx)
			c.Set(common.UpstreamRequestIdKey, "req-upstream")
			common.SetContextKey(c, constant.ContextKeyLocalCountTokens, true)
			usage := &dto.Usage{PromptTokens: 700550, CompletionTokens: 99}
			backfillUpstreamUsageIfEstimated(c, &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: server.URL, ApiKey: "test-key"},
			}, usage)
			assert.Equal(t, 2, calls)
			assert.Equal(t, input, usage.PromptTokens)
			assert.Equal(t, 16, usage.CompletionTokens)
			assert.Equal(t, 896854, usage.PromptTokensDetails.CachedTokens)
			assert.Equal(t, 655, usage.ClaudeCacheCreation5mTokens)
			assert.Equal(t, estimated, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
			assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyUsageBackfilledFromUpstream))
			server.Close()
		}
	}
}
