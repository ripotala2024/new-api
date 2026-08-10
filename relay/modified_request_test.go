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

func TestModifiedRequestInContext(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	testReq := map[string]interface{}{
		"model": "gpt-4",
		"messages": []interface{}{
			map[string]interface{}{"role": "user", "content": "test"},
		},
	}

	common.SetContextKey(c, constant.ContextKeyModifiedRequest, testReq)

	retrieved, exists := common.GetContextKey(c, constant.ContextKeyModifiedRequest)
	require.True(t, exists)
	require.NotNil(t, retrieved)

	reqMap, ok := retrieved.(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, "gpt-4", reqMap["model"])
}
