package relay

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// storeModifiedRequestToContext 必须记录 jsonData 成型后的完整内容，
// 包含网关侧注入的字段（system prompt、thinking 参数），而不只是客户端原始字段。
func TestModifiedRequestToContext_CapturesGatewayInjectedFields(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	jsonData := []byte(`{
		"model": "claude-sonnet-4-5-20250929",
		"messages": [{"role": "user", "content": "test"}],
		"system": "injected by channel setting",
		"thinking": {"type": "enabled", "budget_tokens": 2048},
		"max_tokens": 0
	}`)

	storeModifiedRequestToContext(c, jsonData)

	retrieved, exists := common.GetContextKey(c, constant.ContextKeyModifiedRequest)
	require.True(t, exists, "context key must be set for valid json")
	reqMap, ok := retrieved.(map[string]interface{})
	require.True(t, ok, "stored value must be map[string]interface{}, got %T", retrieved)

	assert.Equal(t, "claude-sonnet-4-5-20250929", reqMap["model"])
	// 网关注入的 system prompt 必须可取回，否则 trace 记录的就不是实际发出的请求
	assert.Equal(t, "injected by channel setting", reqMap["system"])
	// 显式零值不能丢
	assert.Equal(t, float64(0), reqMap["max_tokens"])

	messages, ok := reqMap["messages"].([]interface{})
	require.True(t, ok, "messages must decode to []interface{}, got %T", reqMap["messages"])
	require.Len(t, messages, 1)
	firstMessage, ok := messages[0].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, "user", firstMessage["role"])

	// thinking 是网关补全的嵌套参数，需要完整保留结构
	thinking, ok := reqMap["thinking"].(map[string]interface{})
	require.True(t, ok, "thinking must decode to nested map, got %T", reqMap["thinking"])
	assert.Equal(t, "enabled", thinking["type"])
	assert.Equal(t, float64(2048), thinking["budget_tokens"])
}

// trace 是旁路能力：请求体解析失败时不得写入 context key，也不得 panic 打断主流程。
func TestModifiedRequestToContext_InvalidJSONIsSilentlySkipped(t *testing.T) {
	for _, tc := range []struct {
		name     string
		jsonData []byte
	}{
		{name: "not json", jsonData: []byte("not json")},
		{name: "empty", jsonData: []byte("")},
		{name: "json array not object", jsonData: []byte(`["a","b"]`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)

			require.NotPanics(t, func() {
				storeModifiedRequestToContext(c, tc.jsonData)
			})

			_, exists := common.GetContextKey(c, constant.ContextKeyModifiedRequest)
			assert.False(t, exists, "context key must stay unset when request body cannot be decoded")
		})
	}
}
