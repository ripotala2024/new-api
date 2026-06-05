package sqlexecclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"
)

// Client SqlExec HTTP 客户端
type Client struct {
	baseURL    string
	adminToken string
	httpClient *http.Client
	semaphore  chan struct{} // 并发控制
}

// New 创建客户端实例
// adminToken 优先从参数获取，为空则尝试 env fallback OPS_SITE_ADMIN_TOKEN_BOOTSTRAP
func New(cfg *Config, opts ...Option) (*Client, error) {
	token := cfg.AdminToken
	if token == "" {
		token = os.Getenv("OPS_SITE_ADMIN_TOKEN_BOOTSTRAP")
		if token == "" {
			return nil, ErrNoAdminToken
		}
		fmt.Println("[sqlexecclient] WARNING: admin_token from env fallback (story 0.4 not yet wired)")
	}

	timeout := time.Duration(cfg.SqlExecTimeoutMs) * time.Millisecond
	if timeout == 0 {
		timeout = 5000 * time.Millisecond
	}

	maxConcurrency := cfg.SqlExecMaxConcurrency
	if maxConcurrency == 0 {
		maxConcurrency = 4
	}

	c := &Client{
		baseURL:    cfg.MainStationURL,
		adminToken: token,
		httpClient: &http.Client{Timeout: timeout},
		semaphore:  make(chan struct{}, maxConcurrency),
	}

	for _, opt := range opts {
		opt(c)
	}

	return c, nil
}

// Exec 执行 SQL 模板
func (c *Client) Exec(ctx context.Context, name string, params map[string]interface{}) (*QueryResult, error) {
	// receiver 守护：dev 模式下 admin token 缺失时 New 返回 nil，调用方若忘记守护
	// 直接调 Exec 会在 semaphore 通道操作上 nil deref。这里返回类型化错误，
	// 由 handler 层映射到 503 友好响应（参考 cmd/ops-site/main.go 中 probe_tick 的守护）。
	if c == nil {
		return nil, ErrClientUnavailable
	}
	// 1. semaphore 排队
	select {
	case c.semaphore <- struct{}{}:
		defer func() { <-c.semaphore }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	// 2. 构造请求
	reqBody := Request{
		Name:   name,
		Params: params,
	}
	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/api/sql/exec", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.adminToken)

	// 3. 发送请求
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http request: %w", err)
	}
	defer resp.Body.Close()

	// 4. 解析响应
	var apiResp Response
	if err := json.NewDecoder(resp.Body).Decode(&apiResp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}

	// 5. 错误码映射
	if !apiResp.Success {
		return nil, mapCode(apiResp.Code)
	}

	// 6. 解析 data 为 QueryResult
	var result QueryResult
	if err := json.Unmarshal(apiResp.Data, &result); err != nil {
		return nil, fmt.Errorf("unmarshal query result: %w", err)
	}

	return &result, nil
}
