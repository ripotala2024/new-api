package openai

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAICacheCreationUsageAcrossRelayFormats(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() {
		gin.SetMode(oldMode)
		constant.StreamingTimeout = oldTimeout
	})
	chatBody := `{"id":"chatcmpl_cache","model":"gpt-5.6-luna","choices":[],"usage":{"prompt_tokens":2380,"completion_tokens":5,"total_tokens":2385,"cache_creation_tokens":2377,"prompt_tokens_details":{"cache_write_tokens":2377,"cached_tokens":0}}}`
	// The upstream stream only includes the nested alias, unlike non-stream Chat.
	chatStream := "data: " + `{"id":"chatcmpl_cache","model":"gpt-5.6-luna","choices":[],"usage":{"prompt_tokens":2380,"completion_tokens":5,"total_tokens":2385,"prompt_tokens_details":{"cache_write_tokens":2377,"cached_tokens":0}}}` + "\n\ndata: [DONE]\n\n"
	responsesBody := `{"id":"resp_cache","model":"gpt-5.6-luna","status":"completed","output":[],"usage":{"input_tokens":2380,"output_tokens":5,"total_tokens":2385,"input_tokens_details":{"cache_write_tokens":2377,"cached_tokens":0}}}`
	responsesStream := "data: " + `{"type":"response.completed","response":` + responsesBody + "}\n\ndata: [DONE]\n\n"

	tests := []struct {
		name    string
		body    string
		stream  bool
		handler func(*gin.Context, *relaycommon.RelayInfo, *http.Response) (*dto.Usage, *types.NewAPIError)
	}{
		{"chat", chatBody, false, OpenaiHandler},
		{"chat stream", chatStream, true, OaiStreamHandler},
		{"responses", responsesBody, false, OaiResponsesHandler},
		{"responses stream", responsesStream, true, OaiResponsesStreamHandler},
		{"responses to chat", responsesBody, false, OaiResponsesToChatHandler},
		{"responses stream to chat", responsesStream, true, OaiResponsesToChatStreamHandler},
		{"chat to responses", chatBody, false, OaiChatToResponsesHandler},
		{"chat stream to responses", chatStream, true, OaiChatToResponsesStreamHandler},
		{"responses compaction", responsesBody, false, func(c *gin.Context, _ *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
			return OaiResponsesCompactionHandler(c, resp)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _, resp, info := newResponsesChatTestContext(t, tt.body, tt.stream)
			usage, apiErr := tt.handler(c, info, resp)
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			assert.Equal(t, 2380, usage.PromptTokens)
			assert.Equal(t, 5, usage.CompletionTokens)
			assert.Equal(t, 2385, usage.TotalTokens)
			// 断言归一化访问器而非 PromptTokensDetails 上的具体字段：计费侧
			// （service/text_quota.go calculateTextQuotaSummary 与
			// service/tiered_settle.go BuildTieredTokenParams）读的就是
			// max(PromptTokensDetails.CacheCreationTokensTotal(), GetCacheCreationTokens())。
			// Responses 系列 handler 把别名落在 InputTokensDetails，字段级断言会
			// 把「换了个明细位置」误判成「漏了缓存写入量」。
			assert.Equal(t, 2377, usage.GetCacheCreationTokens(), "缓存写入量必须能被计费读到")
			assert.Zero(t, usage.PromptTokensDetails.CachedTokens)
			if usage.InputTokensDetails != nil {
				assert.Zero(t, usage.InputTokensDetails.CachedTokens)
			}
		})
	}
}
