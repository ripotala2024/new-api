package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestCompleteCacheOnlyUsageDoesNotBecomeBackfillFailure(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	usage := &dto.Usage{CompletionTokens: 4, UsageSemantic: "anthropic"}
	usage.PromptTokensDetails.CachedTokens = 34056
	backfillUpstreamUsageIfEstimated(c, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}, usage)
	details, ok := c.Get("usage_backfill")
	require.True(t, ok)
	assert.Equal(t, "not_needed", details.(map[string]any)["status"])
	assert.Equal(t, 34056, usage.PromptTokensDetails.CachedTokens)
	assert.False(t, common.GetContextKeyBool(c, constant.ContextKeyUsageBackfilledFromUpstream))
}

func TestBackfillUpstreamUsageDelayedLog(t *testing.T) {
	previousClient, previousWaits := httpClient, upstreamUsageBackfillWaits
	httpClient = &http.Client{Timeout: time.Second}
	// Preserve the production retry count, but make the fixture deterministic without sleeping.
	upstreamUsageBackfillWaits = make([]time.Duration, len(previousWaits))
	t.Cleanup(func() { httpClient, upstreamUsageBackfillWaits = previousClient, previousWaits })
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls <= 2 {
			_, _ = io.WriteString(w, `{"success":false,"message":"usage not found"}`)
			return
		}
		_, _ = io.WriteString(w, `{"success":true,"data":{"prompt_tokens":47,"completion_tokens":4,"cache_read_tokens":34056,"cache_creation_tokens":193874,"cache_creation_tokens_5m":193874,"usage_semantic":"anthropic","local_count_tokens":true}}`)
	}))
	t.Cleanup(server.Close)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(ctx)
	c.Set(common.UpstreamRequestIdKey, "late-main-request")
	usage := &dto.Usage{PromptTokens: 2035250}
	require.True(t, TryBackfillUsageFromUpstream(c, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: server.URL, ApiKey: "test-key"},
	}, usage))
	assert.Equal(t, 47, usage.PromptTokens)
	assert.Equal(t, 4, usage.CompletionTokens)
	assert.Equal(t, 34056, usage.PromptTokensDetails.CachedTokens)
	assert.Equal(t, 193874, usage.ClaudeCacheCreation5mTokens)
	status, exists := c.Get("usage_backfill")
	require.True(t, exists)
	assert.Equal(t, "success", status.(map[string]any)["status"])
	assert.Equal(t, 3, status.(map[string]any)["attempts"])
}

func TestBackfillUpstreamUsageMarksAbnormalUpstreamStream(t *testing.T) {
	previousClient, previousWaits := httpClient, upstreamUsageBackfillWaits
	httpClient = &http.Client{Timeout: time.Second}
	upstreamUsageBackfillWaits = []time.Duration{0}
	t.Cleanup(func() { httpClient, upstreamUsageBackfillWaits = previousClient, previousWaits })
	for _, tc := range []struct {
		name, body, status, reason string
		abnormal                   bool
	}{
		{"error", `{"success":true,"data":{"prompt_tokens":47,"completion_tokens":4,"stream_status":{"status":"error","end_reason":"client_gone"}}}`, "warning", "upstream_stream_abnormal", true},
		{"recovered", `{"success":true,"data":{"prompt_tokens":47,"completion_tokens":4,"usage_recovered_from_upstream":true,"stream_status":{"status":"error","end_reason":"client_gone"}}}`, "success", "usage_recovered_from_upstream", true},
		{"ok", `{"success":true,"data":{"prompt_tokens":47,"completion_tokens":4,"stream_status":{"status":"ok","end_reason":"done"}}}`, "success", "usage_found", false},
		{"legacy", `{"success":true,"data":{"prompt_tokens":47,"completion_tokens":4}}`, "success", "usage_found", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(server.Close)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Set(common.UpstreamRequestIdKey, "stream-"+tc.name)
			usage := &dto.Usage{PromptTokens: 2035250}
			require.True(t, TryBackfillUsageFromUpstream(c, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: server.URL, ApiKey: "test-key"}}, usage))
			assert.Equal(t, 47, usage.PromptTokens)
			details := c.MustGet("usage_backfill").(map[string]any)
			assert.Equal(t, tc.status, details["status"])
			assert.Equal(t, tc.reason, details["reason"])
			_, exists := details["upstream_stream_abnormal"]
			assert.Equal(t, tc.abnormal, exists)
			if tc.name == "ok" {
				assert.Equal(t, "ok", details["upstream_stream_status"])
			}
			if tc.name == "legacy" {
				assert.NotContains(t, details, "upstream_stream_status")
			}
		})
	}
}

func TestBackfillUpstreamUsageUsesChannelProxy(t *testing.T) {
	previousClient, previousWaits := httpClient, upstreamUsageBackfillWaits
	// The direct route is deliberately unavailable. Only the channel proxy can serve usage.
	httpClient = &http.Client{Transport: upstreamUsageRejectDirectTransport{}}
	upstreamUsageBackfillWaits = []time.Duration{0}
	t.Cleanup(func() { httpClient, upstreamUsageBackfillWaits = previousClient, previousWaits })
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "main.invalid:30000", r.URL.Host)
		assert.Equal(t, upstreamUsagePath, r.URL.Path)
		assert.Equal(t, "Bearer test-key", r.Header.Get("Authorization"))
		_, _ = io.WriteString(w, `{"success":true,"data":{"prompt_tokens":47,"completion_tokens":4,"cache_read_tokens":34056,"cache_creation_tokens":193874}}`)
	}))
	t.Cleanup(proxy.Close)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set(common.UpstreamRequestIdKey, "proxy-request")
	usage := &dto.Usage{PromptTokens: 2035250}
	require.True(t, TryBackfillUsageFromUpstream(c, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "http://main.invalid:30000", ApiKey: "test-key",
			ChannelSetting: dto.ChannelSettings{Proxy: proxy.URL}},
	}, usage))
	assert.Equal(t, 47, usage.PromptTokens)
	assert.Equal(t, 34056, usage.PromptTokensDetails.CachedTokens)
}

type upstreamUsageRejectDirectTransport struct{}

func (upstreamUsageRejectDirectTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("direct route is unavailable")
}

func TestBackfillUpstreamUsageFailureDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		calls  int
		reason string
	}{
		{"unsupported", 404, "", 1, "http_404"},
		{"unauthorized", 401, "", 1, "http_401"},
		{"rate_limited", 429, "", 3, "http_429"},
		{"not_written_yet", 200, `{"success":false,"message":"secret server details"}`, 3, "usage_not_available"},
		{"invalid_payload", 200, "not json", 3, "invalid_json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previousClient, previousWaits := httpClient, upstreamUsageBackfillWaits
			httpClient = &http.Client{Timeout: time.Second}
			upstreamUsageBackfillWaits = []time.Duration{0, 0, 0}
			t.Cleanup(func() { httpClient, upstreamUsageBackfillWaits = previousClient, previousWaits })
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(server.Close)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Set(common.UpstreamRequestIdKey, "failed-request")
			usage := &dto.Usage{PromptTokens: 2035250}
			require.False(t, TryBackfillUsageFromUpstream(c, &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: server.URL, ApiKey: "test-key"},
			}, usage))
			assert.Equal(t, tc.calls, calls)
			assert.Equal(t, 2035250, usage.PromptTokens)
			status, exists := c.Get("usage_backfill")
			require.True(t, exists)
			assert.Equal(t, tc.reason, status.(map[string]any)["reason"])
			assert.False(t, strings.Contains(fmt.Sprint(status), "secret"))
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}
			other := GenerateTextOtherInfo(c, info, 4, 0.88, 5, 0, 0.025, -1, 0.88)
			assert.Equal(t, status, other.Snapshot()["admin_info"].(map[string]any)["usage_backfill"])
		})
	}
}

func TestRecoveredBillingUsageReplacesEstimatedSidecar(t *testing.T) {
	usage := &dto.Usage{
		PromptTokens: 700550, CompletionTokens: 99,
		UsageSemantic: "anthropic",
		BillingUsage: dto.NewClaudeMessagesBillingUsage(&dto.ClaudeUsage{InputTokens: 700550, OutputTokens: 99}),
	}
	usage.BillingUsage.Estimated = true
	require.True(t, replaceRecoveredBillingUsage(nil, usage, &upstreamUsageData{
		CompletionTokens: 16, CacheReadTokens: 896854, CacheCreationTokens: 655,
		CacheCreationTokens5m: 655, UsageSemantic: "anthropic",
	}))
	actual := effectiveBillingUsage(usage)
	assert.Zero(t, actual.PromptTokens)
	assert.Equal(t, 16, actual.CompletionTokens)
	assert.Equal(t, 896854, actual.PromptTokensDetails.CachedTokens)
	assert.Equal(t, 655, actual.ClaudeCacheCreation5mTokens)
	assert.False(t, usage.BillingUsage.Estimated)
	assert.Equal(t, "upstream_backfill", usage.UsageSource)
	tokens := BuildTieredTokenParams(actual, true, map[string]bool{"cr": true, "cc": true})
	assert.Equal(t, float64(0), tokens.P)
	assert.Equal(t, float64(896854), tokens.CR)
}

func TestRecoveredBillingUsageRejectsLossyLegacySnapshot(t *testing.T) {
	original := &dto.Usage{PromptTokens: 100, CompletionTokens: 9, UsageSemantic: "openai"}
	original.PromptTokensDetails.CacheWriteTokensDetails = &dto.CacheWriteTokenDetails{TTL12hTokens: 20}
	original.PromptTokensDetails.CacheWriteTokens = 20
	original.BillingUsage = dto.NewOpenAIChatBillingUsage(original)
	before := dto.CloneBillingUsage(original.BillingUsage)
	require.False(t, replaceRecoveredBillingUsage(nil, original, &upstreamUsageData{
		PromptTokens: 200, CompletionTokens: 10, CacheCreationTokens: 30, UsageSemantic: "openai",
	}))
	assert.Equal(t, 100, original.PromptTokens)
	assert.Equal(t, before, original.BillingUsage)
}

// The shared Responses accumulator does not have a Gin context (it is used
// by HTTP and WebSocket transports). Its attempt-local estimation flag must
// therefore survive into the host's usage lookup even without a BillingUsage
// sidecar or the legacy ContextKeyLocalCountTokens.
func TestResponsesEstimatedUsageTriggersBackfill(t *testing.T) {
	previousClient, previousWaits := httpClient, upstreamUsageBackfillWaits
	httpClient = &http.Client{Timeout: time.Second}
	upstreamUsageBackfillWaits = []time.Duration{0}
	t.Cleanup(func() { httpClient, upstreamUsageBackfillWaits = previousClient, previousWaits })
	for _, disabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("estimate_disabled_%t", disabled), func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				assert.Equal(t, upstreamUsagePath, r.URL.Path)
				_, _ = io.WriteString(w, `{"success":true,"data":{"prompt_tokens":23,"completion_tokens":7,"usage_semantic":"openai","local_count_tokens":false}}`)
			}))
			defer server.Close()
			enabled := !disabled
			info := &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: server.URL, ApiKey: "fixture-key", UpstreamModelName: "gpt-4o", EstimateTokenBilling: &enabled},
				StreamStatus: relaycommon.NewStreamStatus(),
			}
			info.SetEstimatePromptTokens(100)
			acc := NewResponsesUsageAccumulator(info)
			acc.Observe(&dto.ResponsesStreamResponse{Type: "response.output_text.delta", Delta: "partial output"}, nil)
			usage := acc.Finish()
			assert.Equal(t, !disabled, info.UsageEstimateUsed)
			assert.Equal(t, disabled, info.UsageEstimateSuppressed)
			if disabled { assert.Zero(t, usage.TotalTokens) } else { assert.Equal(t, 100, usage.PromptTokens) }
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			c.Set(common.UpstreamRequestIdKey, "responses-lookup-fixture")
			backfillUpstreamUsageIfEstimated(c, info, usage)
			assert.Equal(t, 1, calls)
			assert.Equal(t, 23, usage.PromptTokens)
			assert.Equal(t, 7, usage.CompletionTokens)
			assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyUsageBackfilledFromUpstream))
		})
	}
}
