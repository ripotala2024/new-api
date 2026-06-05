package erroraggr

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestErrorParser_ParseErrorCode_FromJSON(t *testing.T) {
	parser := NewErrorParser()

	// 第一层：从 JSON 提取
	otherJSON := `{"error_code":"rate_limit_exceeded","request_id":"123"}`
	code := parser.ParseErrorCode("some content", otherJSON)
	assert.Equal(t, "rate_limit_exceeded", code)
}

func TestErrorParser_ParseErrorCode_FromContent(t *testing.T) {
	parser := NewErrorParser()

	tests := []struct {
		content  string
		expected string
	}{
		{"status_code=504, Gateway Timeout", "timeout"},
		{"Error: Rate limit exceeded", "rate_limit"},
		{"status_code=401, Invalid API Key", "invalid_api_key"},
		{"Insufficient quota remaining", "insufficient_quota"},
		{"Model 'gpt-5' not found", "model_not_found"},
		{"status_code=400, Bad request", "bad_request"},
		{"status_code=500, Internal Server Error", "server_error"},
	}

	for _, tt := range tests {
		t.Run(tt.content, func(t *testing.T) {
			code := parser.ParseErrorCode(tt.content, "")
			assert.Equal(t, tt.expected, code)
		})
	}
}

func TestErrorParser_ParseErrorCode_Unknown(t *testing.T) {
	parser := NewErrorParser()

	// 无法匹配，返回 unknown
	code := parser.ParseErrorCode("some random error", "")
	assert.Equal(t, "unknown", code)
}

func TestErrorParser_ParseErrorCode_EmptyInput(t *testing.T) {
	parser := NewErrorParser()

	code := parser.ParseErrorCode("", "")
	assert.Equal(t, "unknown", code)
}

func TestErrorParser_ParseErrorCode_InvalidJSON(t *testing.T) {
	parser := NewErrorParser()

	// 无效 JSON，降级到正则
	code := parser.ParseErrorCode("timeout error", "{invalid json")
	assert.Equal(t, "timeout", code)
}
