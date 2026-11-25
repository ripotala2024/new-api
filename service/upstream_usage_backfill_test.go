package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestResolveConsumeUsageLookupExtraHop(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Log{}, &model.User{}, &model.Token{}, &model.UsageReconciliation{}))
	oldDB, oldLogs, oldClient, oldRedis := model.DB, model.LOG_DB, httpClient, common.RedisEnabled
	model.DB, model.LOG_DB, httpClient, common.RedisEnabled = db, db, &http.Client{Timeout: time.Second}, false
	t.Cleanup(func() { model.DB, model.LOG_DB, httpClient, common.RedisEnabled = oldDB, oldLogs, oldClient, oldRedis })

	var calls atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.Equal(t, "cch-request", r.URL.Query().Get("request_id"))
		assert.Equal(t, "Bearer original-key", r.Header.Get("Authorization"))
		assert.Equal(t, "1", r.Header.Get(UsageLookupDirectHeader))
		fmt.Fprint(w, `{"success":true,"data":{"prompt_tokens":96,"completion_tokens":16,"cache_read_tokens":896854,"usage_semantic":"anthropic","stream_status":{"status":"ok"}}}`)
	}))
	t.Cleanup(upstream.Close)
	base := upstream.URL
	require.NoError(t, db.Create(&model.Channel{Id: 1, Type: 14, Key: "original-key", BaseURL: &base, UsedQuota: 500}).Error)
	entry := model.Log{RequestId: "main-request", UpstreamRequestId: "cch-request", ChannelId: 1, TokenId: 3,
		Type: model.LogTypeConsume, PromptTokens: 500, Other: common.GetJsonString(map[string]any{
			"usage_semantic": "anthropic", "stream_status": map[string]any{"status": "error", "end_reason": "scanner_error"},
			"admin_info": map[string]any{"local_count_tokens": true, "upstream_key_fingerprint": common.Sha256([]byte("original-key"))},
		})}
	require.NoError(t, db.Create(&entry).Error)
	ctx := context.Background()
	_, err = ResolveConsumeUsageLookup(ctx, entry.RequestId, 4, true)
	require.ErrorIs(t, err, model.ErrUsageLookupNotFound)
	_, err = ResolveConsumeUsageLookup(ctx, entry.RequestId, 3, false)
	require.ErrorIs(t, err, model.ErrUsageLookupNotFound)
	assert.Zero(t, calls.Load())

	got, err := ResolveConsumeUsageLookup(ctx, entry.RequestId, 3, true)
	require.NoError(t, err)
	require.EqualValues(t, 1, calls.Load())
	assert.True(t, got.UsageRecoveredFromUpstream)
	assert.Equal(t, 96, got.PromptTokens)
	assert.Equal(t, 896854, got.CacheReadTokens)
	assert.Equal(t, "scanner_error", got.StreamStatus.EndReason)
	assert.Equal(t, "error", got.StreamStatus.Status)
	var stored model.Log
	require.NoError(t, db.First(&stored, entry.Id).Error)
	assert.Equal(t, entry.Quota, stored.Quota)
	assert.Equal(t, entry.PromptTokens, stored.PromptTokens)
	assert.Equal(t, entry.UsageBackfillStatus, stored.UsageBackfillStatus)
	assert.Contains(t, stored.Other, `"usage_lookup_recovery"`)
	assert.Contains(t, stored.Other, `"upstream_request_id":"cch-request"`)
	assert.Contains(t, stored.Other, `"cache_read_tokens":896854`)
	assert.Contains(t, stored.Other, `"stream_status":{"status":"ok"}`)

	unavailable := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(unavailable.Close)
	require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", 1).Update("base_url", unavailable.URL).Error)
	_, err = ResolveConsumeUsageLookup(ctx, entry.RequestId, 3, true)
	require.ErrorIs(t, err, model.ErrUsageLookupNotFound)
	require.NoError(t, db.Model(&entry).Update("other", `{"usage_semantic":"anthropic","stream_status":{"status":"error"}}`).Error)
	got, err = ResolveConsumeUsageLookup(ctx, entry.RequestId, 3, true)
	require.NoError(t, err)
	assert.False(t, got.UsageRecoveredFromUpstream)
	assert.Equal(t, 500, got.PromptTokens)
	assert.Equal(t, "error", got.StreamStatus.Status)

	require.NoError(t, db.Create(&model.User{Id: 7, Username: "billed", Quota: 200000, UsedQuota: 500, RequestCount: 1}).Error)
	require.NoError(t, db.Create(&model.Token{Id: 3, UserId: 7, Key: "local", RemainQuota: 200000, UsedQuota: 500}).Error)
	require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", 1).Update("base_url", base).Error)
	eligible := common.GetJsonString(map[string]any{
		"usage_semantic": "anthropic", "stream_status": map[string]any{"status": "error", "end_reason": "scanner_error"},
		"admin_info": map[string]any{
			"billing_settlement_status": "settled", "token_dept_id": 0, "local_count_tokens": true,
			"reconciliation_pricing": types.PriceData{ModelPrice: -1, ModelRatio: 1, CompletionRatio: 1, CacheRatio: 0.1,
				GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}},
		},
	})
	require.NoError(t, db.Model(&entry).Updates(map[string]any{
		"user_id": 7, "quota": 500, "other": eligible, "usage_backfill_status": "failed",
	}).Error)
	for range 2 {
		got, err = ResolveConsumeUsageLookup(ctx, entry.RequestId, 3, true)
		require.NoError(t, err)
		assert.True(t, got.UsageRecoveredFromUpstream)
		require.EqualValues(t, 2, calls.Load(), "after settlement the stored usage serves repeated lookups")
	}
	require.NoError(t, db.First(&stored, entry.Id).Error)
	assert.Equal(t, 89797, stored.Quota)
	assert.Equal(t, 96, stored.PromptTokens)
	assert.Equal(t, 16, stored.CompletionTokens)
	assert.Equal(t, "success", stored.UsageBackfillStatus)
	assert.Contains(t, stored.Other, `"usage_lookup_recovery"`)
	assert.Contains(t, stored.Other, `"status":"error"`)
	receipt, err := model.GetUsageReconciliation(entry.RequestId)
	require.NoError(t, err)
	assert.Equal(t, 89297, receipt.Delta)
	var user model.User
	require.NoError(t, db.First(&user, 7).Error)
	assert.Equal(t, 110703, user.Quota)
	assert.Equal(t, 89797, user.UsedQuota)
	assert.Equal(t, 1, user.RequestCount)
}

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
			assert.Equal(t, status, other["admin_info"].(map[string]any)["usage_backfill"])
		})
	}
}
