package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

type Config struct {
	BaseURL    string
	APIKey     string
	Timeout    time.Duration
	MaxIdleCon int
}

type Client struct {
	cfg  Config
	http *http.Client
}

func New(cfg Config) *Client {
	if cfg.MaxIdleCon < 4 {
		cfg.MaxIdleCon = 8
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 120 * time.Second
	}
	return &Client{
		cfg: cfg,
		http: &http.Client{
			Timeout: cfg.Timeout,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
			Transport: &http.Transport{
				MaxIdleConnsPerHost: cfg.MaxIdleCon,
				IdleConnTimeout:     90 * time.Second,
			},
		},
	}
}

func (c *Client) CloseIdleConnections() { c.http.CloseIdleConnections() }

type chatBody struct {
	Model         string                 `json:"model"`
	Messages      []map[string]string    `json:"messages"`
	MaxTokens     int                    `json:"max_tokens"`
	Temperature   float64                `json:"temperature"`
	Stream        bool                   `json:"stream"`
	StreamOptions map[string]interface{} `json:"stream_options,omitempty"`
}

type chatResp struct {
	Choices []struct{} `json:"choices"`
	Usage   *usageWire `json:"usage"`
}

type usageWire struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	PromptDetails    struct {
		CachedTokens   int `json:"cached_tokens"`
		CachedCreation int `json:"cache_creation_input_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionDetails struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

func (c *Client) Chat(ctx context.Context, req ChatRequest) (result Result) {
	defer func() {
		if c.cfg.APIKey != "" {
			result.ErrorMsg = strings.ReplaceAll(result.ErrorMsg, c.cfg.APIKey, "[REDACTED]")
		}
	}()
	body := chatBody{
		Model: req.Model, MaxTokens: req.MaxTokens, Temperature: req.Temperature,
		Stream: req.Stream,
	}
	if req.System != "" {
		body.Messages = append(body.Messages, map[string]string{"role": "system", "content": req.System})
	}
	body.Messages = append(body.Messages, map[string]string{"role": "user", "content": req.User})
	if req.Stream {
		body.StreamOptions = map[string]interface{}{"include_usage": true}
	}
	raw, _ := json.Marshal(body)

	url := strings.TrimRight(c.cfg.BaseURL, "/") + "/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return Result{ErrorKind: KindUnknown, ErrorMsg: err.Error()}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	if req.Stream {
		httpReq.Header.Set("Accept", "text/event-stream")
	}

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return classifyTransport(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024+1))
		if err != nil || len(msg) > 64*1024 {
			msg = []byte(http.StatusText(resp.StatusCode))
		}
		safe := string(msg)
		if c.cfg.APIKey != "" {
			safe = strings.ReplaceAll(safe, c.cfg.APIKey, "[REDACTED]")
		}
		return Result{StatusCode: resp.StatusCode, ErrorKind: classifyHTTP(resp.StatusCode), ErrorMsg: trim(safe)}
	}
	if req.Stream {
		return parseSSE(resp.Body, resp.StatusCode)
	}
	return parseJSON(resp.Body, resp.StatusCode)
}

func parseJSON(r io.Reader, code int) Result {
	var cr chatResp
	if err := json.NewDecoder(r).Decode(&cr); err != nil {
		return Result{StatusCode: code, ErrorKind: KindParse, ErrorMsg: err.Error()}
	}
	if cr.Usage == nil {
		return Result{StatusCode: code, ErrorKind: KindOK, Estimated: true}
	}
	return Result{StatusCode: code, ErrorKind: KindOK, Usage: toUsage(cr.Usage)}
}

func toUsage(u *usageWire) Usage {
	total := u.TotalTokens
	if total == 0 {
		total = u.PromptTokens + u.CompletionTokens
	}
	return Usage{
		Prompt: u.PromptTokens, Completion: u.CompletionTokens,
		CacheReadTokens: u.PromptDetails.CachedTokens, CacheCreationTokens: u.PromptDetails.CachedCreation,
		ReasoningTokens: u.CompletionDetails.ReasoningTokens, Total: total,
	}
}

func classifyTransport(err error) Result {
	var nerr net.Error
	if errors.As(err, &nerr) && nerr.Timeout() {
		return Result{ErrorKind: KindTimeout, ErrorMsg: err.Error()}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return Result{ErrorKind: KindTimeout, ErrorMsg: err.Error()}
	}
	if errors.Is(err, context.Canceled) {
		return Result{ErrorKind: KindCanceled, ErrorMsg: "canceled"}
	}
	return Result{ErrorKind: KindNetwork, ErrorMsg: err.Error()}
}

func classifyHTTP(code int) ErrorKind {
	switch {
	case code == 401 || code == 403:
		return KindAuth
	case code == 429:
		return KindRateLimit
	case code >= 500:
		return Kind5xx
	case code >= 400:
		return Kind4xx
	}
	return KindUnknown
}

func trim(s string) string {
	if len(s) > 500 {
		return s[:500]
	}
	return s
}

func parseSSE(r io.Reader, code int) Result {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	var lastUsage *usageWire
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var frame chatResp
		if err := json.Unmarshal([]byte(payload), &frame); err != nil {
			continue // 容忍单帧解析失败
		}
		if frame.Usage != nil {
			lastUsage = frame.Usage
		}
	}
	if err := scanner.Err(); err != nil {
		return Result{StatusCode: code, ErrorKind: KindParse, ErrorMsg: err.Error()}
	}
	if lastUsage == nil {
		return Result{StatusCode: code, ErrorKind: KindOK, Estimated: true}
	}
	return Result{StatusCode: code, ErrorKind: KindOK, Usage: toUsage(lastUsage)}
}
