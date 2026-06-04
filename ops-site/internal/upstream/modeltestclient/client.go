package modeltestclient

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

// clientImpl 是 Client 接口的默认实现，持有一个可注入的 http.Client。
type clientImpl struct {
	httpClient *http.Client
}

// New 返回默认配置的 Client。
// 注：HTTP 超时由 Test 内部用 ctx 控制；这里不在 http.Client 上设 Timeout。
func New() Client {
	return &clientImpl{
		httpClient: &http.Client{},
	}
}

// NewWithHTTPClient 测试钩子：注入自定义 http.Client（如 httptest.NewServer 的 Client）。
func NewWithHTTPClient(hc *http.Client) Client {
	return &clientImpl{httpClient: hc}
}

// Test 按 ProviderType 路由到具体 provider 实现。
func (c *clientImpl) Test(ctx context.Context, req TestRequest) TestResult {
	if req.Timeout <= 0 {
		req.Timeout = 30 * time.Second
	}
	switch req.ProviderType {
	case ProviderOpenAI, ProviderOpenAICompatible:
		return c.testOpenAI(ctx, req)
	case ProviderClaude:
		return c.testClaude(ctx, req)
	case ProviderGemini:
		return c.testGemini(ctx, req)
	default:
		return TestResult{
			ErrorMessage: fmt.Sprintf("unsupported provider_type: %s", req.ProviderType),
			OccurredAt:   time.Now().UTC(),
		}
	}
}

// truncate 把 s 截断到 max 个字节；超出时追加 ...[truncated]。
// 注：prompt/response 已知为 UTF-8，截断点可能落在多字节字符内部，
// 此处以字节计，仅用于日志展示，不影响业务正确性。
func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "...[truncated]"
}

// 以下三个方法是 B2 期临时占位，将在 B3/B4/B5 中被对应 provider 文件的实现替换。
// 临时实现仅返回错误，使 B2 commit 自身可编译。

func (c *clientImpl) testOpenAI(ctx context.Context, req TestRequest) TestResult {
	return TestResult{ErrorMessage: "openai provider not implemented (B3 pending)", OccurredAt: time.Now().UTC()}
}

func (c *clientImpl) testClaude(ctx context.Context, req TestRequest) TestResult {
	return TestResult{ErrorMessage: "claude provider not implemented (B4 pending)", OccurredAt: time.Now().UTC()}
}

func (c *clientImpl) testGemini(ctx context.Context, req TestRequest) TestResult {
	return TestResult{ErrorMessage: "gemini provider not implemented (B5 pending)", OccurredAt: time.Now().UTC()}
}
