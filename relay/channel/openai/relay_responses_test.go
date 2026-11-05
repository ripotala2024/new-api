package openai

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOaiResponsesHandler_ModelMasking(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil).WithContext(context.Background())
	common.SetContextKey(c, constant.ContextKeyPreInterceptModel, "gpt-5-original")

	body := `{"id":"r1","model":"real-model","usage":{"input_tokens":1,"output_tokens":2,"total_tokens":3}}`
	resp := &http.Response{
		StatusCode: 200,
		Body:       io.NopCloser(bytes.NewBufferString(body)),
		Header:     make(http.Header),
	}

	usage, apiErr := OaiResponsesHandler(c, nil, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)

	out := rec.Body.String()
	require.Contains(t, out, `"model":"gpt-5-original"`)
	require.NotContains(t, out, `"model":"real-model"`)
	_ = types.RelayFormatOpenAIResponses
}
