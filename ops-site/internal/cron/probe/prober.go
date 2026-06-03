// ops-site/internal/cron/probe/prober.go
package probe

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Channel 精简的渠道结构（从 sqlexecclient 获取）
type Channel struct {
	ID      int    `json:"id"`
	Type    int    `json:"type"`
	Key     string `json:"key"`
	BaseURL string `json:"base_url"`
	Models  string `json:"models"`
}

// ProbeResult 单次探活结果
type ProbeResult struct {
	Endpoint     string
	HTTPStatus   int
	ErrorMsg     string
	DurationMs   int
	MetadataJSON string // 成功时保存上游返回的 model 列表等
}

// Prober 探活接口
type Prober interface {
	Probe(ctx context.Context, channel *Channel) ProbeResult
}

// DefaultProber 默认探活器实现
type DefaultProber struct {
	client *http.Client
}

// NewDefaultProber 创建默认探活器
func NewDefaultProber() *DefaultProber {
	return &DefaultProber{
		client: &http.Client{
			Transport: &http.Transport{
				MaxIdleConnsPerHost: 4,
				IdleConnTimeout:     30 * time.Second,
			},
		},
	}
}

// Probe 执行探活（OpenAI 兼容上游）
func (p *DefaultProber) Probe(ctx context.Context, channel *Channel) ProbeResult {
	start := time.Now()
	result := ProbeResult{}

	// 构造探活 endpoint (GET /v1/models)
	endpoint := fmt.Sprintf("%s/v1/models", channel.BaseURL)
	result.Endpoint = endpoint

	// 创建请求
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		result.ErrorMsg = truncateError(err.Error(), 500)
		return result
	}

	// 设置 Authorization header
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", channel.Key))

	// 发送请求
	resp, err := p.client.Do(req)
	duration := time.Since(start)
	result.DurationMs = int(duration.Milliseconds())

	if err != nil {
		result.ErrorMsg = truncateError(err.Error(), 500)
		return result
	}
	defer resp.Body.Close()

	result.HTTPStatus = resp.StatusCode

	// 读取响应体（用于 metadata）
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		result.ErrorMsg = truncateError(fmt.Sprintf("read body failed: %v", err), 500)
		return result
	}

	// 2xx 视为成功，保存 metadata
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		result.MetadataJSON = string(body)
	} else {
		result.ErrorMsg = truncateError(string(body), 500)
	}

	return result
}

// truncateError 截断错误信息到指定长度
func truncateError(msg string, maxLen int) string {
	runes := []rune(msg)
	if len(runes) > maxLen {
		return string(runes[:maxLen])
	}
	return msg
}
