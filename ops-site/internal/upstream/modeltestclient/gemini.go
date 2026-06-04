package modeltestclient

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

type geminiReq struct {
	Contents []geminiContent `json:"contents"`
	GenConf  geminiGenConf   `json:"generationConfig"`
}

type geminiContent struct {
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text string `json:"text"`
}

type geminiGenConf struct {
	MaxOutputTokens int `json:"maxOutputTokens"`
}

type geminiResp struct {
	Candidates []struct {
		Content struct {
			Parts []geminiPart `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
}

// geminiURL 拼接 generateContent endpoint。
func geminiURL(baseURL, model, apiKey string) string {
	base := strings.TrimRight(baseURL, "/")
	return fmt.Sprintf("%s/v1beta/models/%s:generateContent?key=%s",
		base, url.PathEscape(model), url.QueryEscape(apiKey))
}

// geminiJoinText 拼接 candidates[0].content.parts 中的 text。
func geminiJoinText(parts []geminiPart) string {
	var sb strings.Builder
	for _, p := range parts {
		sb.WriteString(p.Text)
	}
	return sb.String()
}

func (c *clientImpl) testGemini(ctx context.Context, req TestRequest) TestResult {
	start := time.Now()
	res := TestResult{OccurredAt: start.UTC()}

	body, err := common.Marshal(geminiReq{
		Contents: []geminiContent{{Parts: []geminiPart{{Text: req.Prompt}}}},
		GenConf:  geminiGenConf{MaxOutputTokens: 1024},
	})
	if err != nil {
		res.ErrorMessage = "marshal: " + err.Error()
		return res
	}

	ctx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, geminiURL(req.BaseURL, req.Model, req.APIKey), bytes.NewReader(body))
	if err != nil {
		res.ErrorMessage = "new request: " + err.Error()
		return res
	}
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
	var parsed geminiResp
	if err := common.Unmarshal(rb, &parsed); err != nil {
		res.ErrorMessage = "invalid response: " + truncate(string(rb), 200)
		return res
	}
	if len(parsed.Candidates) == 0 || len(parsed.Candidates[0].Content.Parts) == 0 {
		res.ErrorMessage = "empty candidates"
		return res
	}
	res.Response = truncate(geminiJoinText(parsed.Candidates[0].Content.Parts), maxResponseLen)
	return res
}
