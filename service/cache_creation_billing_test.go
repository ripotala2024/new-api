package service

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCacheCreationAliasesReachBilling(t *testing.T) {
	tests := []struct {
		name string
		body string
		want int
	}{
		{"chat", `{"prompt_tokens":2380,"completion_tokens":5,"cache_creation_tokens":2377,"prompt_tokens_details":{"cache_write_tokens":2377,"cached_tokens":0}}`, 2979},
		{"responses", `{"input_tokens":2380,"output_tokens":5,"input_tokens_details":{"cache_write_tokens":2377,"cached_tokens":0}}`, 2979},
		{"cache hit and creation", `{"input_tokens":2380,"output_tokens":5,"input_tokens_details":{"cache_write_tokens":1000,"cached_tokens":1000}}`, 1735},
		{"gpt-5.5 without creation", `{"input_tokens":2380,"output_tokens":5,"input_tokens_details":{"cached_tokens":0}}`, 2385},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var raw dto.Usage
			require.NoError(t, common.UnmarshalJsonStr(tt.body, &raw))
			usage := relayconvert.UsageFromResponsesUsage(&raw)
			if raw.PromptTokens != 0 {
				usage = relayconvert.UsageFromChatUsage(&raw)
			}
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			creationRatio, _ := ratio_setting.GetCreateCacheRatio("gpt-5.6-luna")
			info := &relaycommon.RelayInfo{
				OriginModelName: "gpt-5.6-luna",
				StartTime:       time.Now(),
				PriceData: types.PriceData{
					ModelRatio: 1, CompletionRatio: 1, CacheRatio: 0.1,
					CacheCreationRatio: creationRatio,
					GroupRatioInfo:     types.GroupRatioInfo{GroupRatio: 1},
				},
			}
			summary := calculateTextQuotaSummary(ctx, info, usage)
			assert.Equal(t, tt.want, summary.Quota)
			assert.Equal(t, 2380, summary.PromptTokens)
			assert.Equal(t, raw.GetCacheCreationTokens(), summary.CacheCreationTokens)
			assert.Equal(t, raw.GetCacheCreationTokens(), cacheWriteTokensTotal(summary))
			params := BuildTieredTokenParams(usage, false, map[string]bool{"cc": true, "cr": true})
			assert.Equal(t, float64(summary.CacheCreationTokens), params.CC)
			assert.Equal(t, float64(2380-summary.CacheTokens-summary.CacheCreationTokens), params.P)
		})
	}
}
