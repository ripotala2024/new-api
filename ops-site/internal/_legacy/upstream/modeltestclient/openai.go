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

type openaiReq struct {
	Model     string      `json:"model"`
	Messages  []openaiMsg `json:"messages"`
	Stream    bool        `json:"stream"`
	MaxTokens int         `json:"max_tokens"`
}

type openaiMsg struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type openaiResp struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

func (c *clientImpl) testOpenAI(ctx context.Context, req TestRequest) TestResult {
	start := time.Now()
	res := TestResult{OccurredAt: start.UTC()}

	body, err := common.Marshal(openaiReq{
		Model:     req.Model,
		Messages:  []openaiMsg{{Role: "user", Content: req.Prompt}},
		Stream:    false,
		MaxTokens: 1024,
	})
	if err != nil {
		res.ErrorMessage = "marshal: " + err.Error()
		return res
	}

	url := strings.TrimRight(req.BaseURL, "/") + "/chat/completions"
	ctx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		res.ErrorMessage = "new request: " + err.Error()
		return res
	}
	httpReq.Header.Set("Authorization", "Bearer "+req.APIKey)
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	res.LatencyMs = time.Since(start).Milliseconds()
	if err != nil {
		res.ErrorMessage = err.Error()
		return res
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	res.StatusCode = resp.StatusCode
	res.RawBody = truncate(string(respBody), maxRawBodyLen)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		res.ErrorMessage = fmt.Sprintf("upstream returned %d", resp.StatusCode)
		return res
	}

	var parsed openaiResp
	if err := common.Unmarshal(respBody, &parsed); err != nil {
		res.ErrorMessage = "invalid response: " + truncate(string(respBody), 200)
		return res
	}
	if len(parsed.Choices) == 0 {
		res.ErrorMessage = "empty choices"
		return res
	}
	res.Response = truncate(parsed.Choices[0].Message.Content, maxResponseLen)
	return res
}
