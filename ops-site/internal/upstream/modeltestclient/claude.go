package modeltestclient

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

type claudeReq struct {
	Model     string      `json:"model"`
	MaxTokens int         `json:"max_tokens"`
	Messages  []claudeMsg `json:"messages"`
}

type claudeMsg struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type claudeRespBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type claudeResp struct {
	Content []claudeRespBlock `json:"content"`
}

// claudeURL 构造 messages endpoint，处理 base_url 含 /v1 的情况。
func claudeURL(baseURL string) string {
	base := strings.TrimRight(baseURL, "/")
	if strings.HasSuffix(base, "/v1") {
		base = strings.TrimSuffix(base, "/v1")
	}
	return base + "/v1/messages"
}

// claudeJoinText 把 type=text 的 block 拼接成单一字符串。
func claudeJoinText(blocks []claudeRespBlock) string {
	var sb strings.Builder
	for _, b := range blocks {
		if b.Type == "text" {
			sb.WriteString(b.Text)
		}
	}
	return sb.String()
}

func (c *clientImpl) testClaude(ctx context.Context, req TestRequest) TestResult {
	start := time.Now()
	res := TestResult{OccurredAt: start.UTC()}

	body, err := common.Marshal(claudeReq{
		Model:     req.Model,
		MaxTokens: 1024,
		Messages:  []claudeMsg{{Role: "user", Content: req.Prompt}},
	})
	if err != nil {
		res.ErrorMessage = "marshal: " + err.Error()
		return res
	}

	url := claudeURL(req.BaseURL)
	ctx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		res.ErrorMessage = "new request: " + err.Error()
		return res
	}
	httpReq.Header.Set("x-api-key", req.APIKey)
	httpReq.Header.Set("anthropic-version", "2023-06-01")
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	res.LatencyMs = time.Since(start).Milliseconds()
	if err != nil {
		res.ErrorMessage = err.Error()
		return res
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(resp.Body)
	res.StatusCode = resp.StatusCode
	res.RawBody = truncate(string(rb), maxRawBodyLen)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		res.ErrorMessage = fmt.Sprintf("upstream returned %d", resp.StatusCode)
		return res
	}
	var parsed claudeResp
	if err := common.Unmarshal(rb, &parsed); err != nil {
		res.ErrorMessage = "invalid response: " + truncate(string(rb), 200)
		return res
	}
	res.Response = truncate(claudeJoinText(parsed.Content), maxResponseLen)
	return res
}
