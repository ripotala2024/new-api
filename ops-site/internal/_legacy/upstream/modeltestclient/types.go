package modeltestclient

import (
	"context"
	"time"
)

// TestRequest 一次模型调用请求
type TestRequest struct {
	ProviderType string
	BaseURL      string
	APIKey       string
	Model        string
	Prompt       string
	Timeout      time.Duration
}

// TestResult 一次模型调用结果
type TestResult struct {
	StatusCode   int       // HTTP 状态码（0 = 请求未完成）
	LatencyMs    int64     // 端到端延迟
	Response     string    // 模型返回的文本（已截断 8000）
	RawBody      string    // 原始响应（已截断 4000，仅排错用）
	ErrorMessage string    // 错误描述
	OccurredAt   time.Time // 完成时间戳
}

// Client 上游模型测试客户端
type Client interface {
	Test(ctx context.Context, req TestRequest) TestResult
}

const (
	maxResponseLen = 8000
	maxRawBodyLen  = 4000

	ProviderOpenAI           = "openai"
	ProviderOpenAICompatible = "openai-compatible"
	ProviderClaude           = "claude"
	ProviderGemini           = "gemini"
)
