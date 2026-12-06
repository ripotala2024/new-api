package openai

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenaiStreamHandler_DisableEstimateTokenBilling_NoFallbackEstimation(t *testing.T) {
	prevStreamingTimeout := constant.StreamingTimeout
	if constant.StreamingTimeout <= 0 {
		constant.StreamingTimeout = 30
	}
	t.Cleanup(func() { constant.StreamingTimeout = prevStreamingTimeout })

	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	common.SetContextKey(c, constant.ContextKeyChannelEstimateTokenBilling, false)

	sseBody := "data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hello world\",\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"type\":\"function\",\"function\":{\"name\":\"fn\",\"arguments\":\"{}\"}}]}}]}\n\n" +
		"data: [DONE]\n\n"

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(bytes.NewBufferString(sseBody)),
	}

	info := &relaycommon.RelayInfo{
		RelayFormat:                 types.RelayFormatOpenAI,
		IsStream:                    true,
		DisablePing:                 true,
		DisableEstimateTokenBilling: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName:    "gpt-4o",
			EstimateTokenBilling: new(bool),
		},
	}

	usage, apiErr := OaiStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, 0, usage.PromptTokens)
	assert.Equal(t, 0, usage.CompletionTokens)
	assert.Equal(t, 0, usage.TotalTokens)
	assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
}

func TestOpenaiHandler_DisableEstimateTokenBilling_NoFallbackEstimation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	common.SetContextKey(c, constant.ContextKeyChannelEstimateTokenBilling, false)

	respJSON := `{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"hello world"},"finish_reason":"stop"}],"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}`
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewBufferString(respJSON)),
	}

	info := &relaycommon.RelayInfo{
		RelayFormat:                 types.RelayFormatOpenAI,
		DisableEstimateTokenBilling: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName:    "gpt-4o",
			EstimateTokenBilling: new(bool),
		},
	}

	usage, apiErr := OpenaiHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, 0, usage.PromptTokens)
	assert.Equal(t, 0, usage.CompletionTokens)
	assert.Equal(t, 0, usage.TotalTokens)
	assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
}

func TestOaiResponsesStreamHandler_DisableEstimateTokenBilling_NoFallbackEstimation(t *testing.T) {
	prevStreamingTimeout := constant.StreamingTimeout
	if constant.StreamingTimeout <= 0 {
		constant.StreamingTimeout = 30
	}
	t.Cleanup(func() { constant.StreamingTimeout = prevStreamingTimeout })

	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(c, constant.ContextKeyChannelEstimateTokenBilling, false)

	sseBody := "event: response.output_text.delta\n" +
		"data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial streamed text\"}\n\n"

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(bytes.NewBufferString(sseBody)),
	}

	info := &relaycommon.RelayInfo{
		RelayFormat:                 types.RelayFormatOpenAIResponses,
		IsStream:                    true,
		DisableEstimateTokenBilling: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName:    "gpt-4o",
			EstimateTokenBilling: new(bool),
		},
	}
	info.SetEstimatePromptTokens(0)

	usage, apiErr := OaiResponsesStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, 0, usage.PromptTokens)
	assert.Equal(t, 0, usage.CompletionTokens)
	assert.Equal(t, 0, usage.TotalTokens)
}

func TestOpenAIChatUsageAliasesPreserveNativeBillingWithoutEstimates(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousTimeout := constant.StreamingTimeout
	if constant.StreamingTimeout <= 0 {
		constant.StreamingTimeout = 30
	}
	t.Cleanup(func() { constant.StreamingTimeout = previousTimeout })

	const chunk = `{"id":"chat-1","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[],"usage":{"input_tokens":90,"output_tokens":20,"input_tokens_details":{"cached_tokens":40}}}`
	const emptyChunk = `{"id":"chat-1","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[]}`
	for _, tc := range []struct {
		name   string
		body   string
		stream bool
	}{
		{"json", `{"id":"chat-1","object":"chat.completion","created":1,"model":"gpt-4o","choices":[],"usage":{"input_tokens":90,"output_tokens":20,"input_tokens_details":{"cached_tokens":40}}}`, false},
		{"final SSE event", "data: " + chunk + "\n\ndata: [DONE]\n\n", true},
		{"penultimate SSE event", "data: " + chunk + "\n\ndata: " + emptyChunk + "\n\ndata: [DONE]\n\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			common.SetContextKey(c, constant.ContextKeyChannelEstimateTokenBilling, false)
			info := &relaycommon.RelayInfo{
				RelayFormat: types.RelayFormatOpenAI, IsStream: tc.stream, DisablePing: true,
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: "gpt-4o", EstimateTokenBilling: common.GetPointer(false),
				},
			}
			contentType := "application/json"
			handler := OpenaiHandler
			if tc.stream {
				contentType = "text/event-stream"
				handler = OaiStreamHandler
			}
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{contentType}},
				Body:       io.NopCloser(bytes.NewBufferString(tc.body)),
			}
			usage, apiErr := handler(c, info, resp)
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			assert.Equal(t, 90, usage.PromptTokens)
			assert.Equal(t, 20, usage.CompletionTokens)
			assert.Equal(t, 110, usage.TotalTokens)
			assert.Equal(t, 40, usage.PromptTokensDetails.CachedTokens)
			assert.False(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
			assert.False(t, info.UsageEstimateSuppressed)
		})
	}
}
