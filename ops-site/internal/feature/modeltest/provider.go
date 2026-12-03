package modeltest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	maxRespLen = 4000
	reqTimeout = 60 * time.Second
)

// TestRequest 单模型测试入参。url+sk 由用户手输，仅用于本次请求，绝不持久化。
type TestRequest struct {
	URL      string
	SK       string
	Model    string
	Mode     string
	Protocol string
	Prompt   string
	Answer   string // 非空时做包含式判分
}

// TestResult 单模型测试结果（用于 JSON 返回；不含 sk/url）。
type TestResult struct {
	Model     string `json:"model"`
	OK        bool   `json:"ok"`
	Content   string `json:"content,omitempty"`
	ImageURL  string `json:"image_url,omitempty"`
	Verdict   string `json:"verdict,omitempty"` // pass/fail/""（无标准答案时空）
	LatencyMs int64  `json:"latency_ms"`
	Status    int    `json:"status"`
	Err       string `json:"err,omitempty"`
}

// runOne 按模型 provider 路由，直连用户 url+sk 发起一次测试。
func runOne(ctx context.Context, req TestRequest) TestResult {
	ctx, cancel := context.WithTimeout(ctx, reqTimeout)
	defer cancel()
	start := time.Now()
	res := TestResult{Model: req.Model}

	protocol := req.Protocol
	if protocol == "" {
		protocol = providerOf(req.Model)
	}
	var content, imgURL string
	var status int
	var err error
	switch protocol {
	case protocolClaudeMessages:
		content, status, err = callClaude(ctx, req)
	case protocolGeminiContent:
		content, status, err = callGemini(ctx, req, false)
	case protocolGeminiImage:
		imgURL, status, err = callGemini(ctx, req, true)
	case protocolOpenAIImages:
		imgURL, status, err = callImage(ctx, req, "/images/generations")
	case protocolMiniMaxImage:
		imgURL, status, err = callImage(ctx, req, "/images/generations")
	case protocolOpenAIResponses:
		content, status, err = callOpenAIResponses(ctx, req)
	default:
		content, status, err = callOpenAI(ctx, req)
	}
	res.LatencyMs = time.Since(start).Milliseconds()
	res.Status = status
	if err != nil {
		res.Err = err.Error()
		return res
	}
	res.OK = true
	res.Content = truncate(content, maxRespLen)
	res.ImageURL = imgURL
	if req.Answer != "" {
		if strings.Contains(content, strings.TrimSpace(req.Answer)) {
			res.Verdict = "pass"
		} else {
			res.Verdict = "fail"
		}
	}
	return res
}

var httpClient = &http.Client{}

// doJSON 发 POST JSON 请求，归一非 2xx 为 error。
func doJSON(ctx context.Context, method, url string, headers map[string]string, body any, out any) (int, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rdr = bytes.NewReader(b)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, url, rdr)
	if err != nil {
		return 0, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		httpReq.Header.Set(k, v)
	}
	resp, err := httpClient.Do(httpReq)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("上游返回 %d：%s", resp.StatusCode, truncate(string(raw), 200))
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, fmt.Errorf("响应解析失败：%s", truncate(string(raw), 200))
		}
	}
	return resp.StatusCode, nil
}

func openAIURL(base, endpoint string) string {
	base = strings.TrimRight(base, "/")
	if !strings.HasSuffix(base, "/v1") {
		base += "/v1"
	}
	return base + endpoint
}

func callOpenAI(ctx context.Context, req TestRequest) (string, int, error) {
	u := openAIURL(req.URL, "/chat/completions")
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	st, err := doJSON(ctx, http.MethodPost, u,
		map[string]string{"Authorization": "Bearer " + req.SK},
		map[string]any{
			"model":      req.Model,
			"messages":   []map[string]string{{"role": "user", "content": req.Prompt}},
			"stream":     false,
			"max_tokens": 1024,
		}, &out)
	if err != nil {
		return "", st, err
	}
	if len(out.Choices) == 0 {
		return "", st, fmt.Errorf("空 choices")
	}
	return out.Choices[0].Message.Content, st, nil
}

func callClaude(ctx context.Context, req TestRequest) (string, int, error) {
	base := strings.TrimRight(req.URL, "/")
	base = strings.TrimSuffix(base, "/v1")
	u := base + "/v1/messages"
	var out struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	st, err := doJSON(ctx, http.MethodPost, u,
		map[string]string{"x-api-key": req.SK, "anthropic-version": "2023-06-01"},
		map[string]any{
			"model":      req.Model,
			"max_tokens": 1024,
			"messages":   []map[string]string{{"role": "user", "content": req.Prompt}},
		}, &out)
	if err != nil {
		return "", st, err
	}
	var sb strings.Builder
	for _, b := range out.Content {
		if b.Type == "text" {
			sb.WriteString(b.Text)
		}
	}
	return sb.String(), st, nil
}

func callOpenAIResponses(ctx context.Context, req TestRequest) (string, int, error) {
	u := openAIURL(req.URL, "/responses")
	var out struct {
		OutputText string `json:"output_text"`
		Output     []struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	st, err := doJSON(ctx, http.MethodPost, u,
		map[string]string{"Authorization": "Bearer " + req.SK},
		map[string]any{"model": req.Model, "input": req.Prompt, "max_output_tokens": 1024}, &out)
	if err != nil {
		return "", st, err
	}
	if out.OutputText != "" {
		return out.OutputText, st, nil
	}
	var sb strings.Builder
	for _, item := range out.Output {
		for _, part := range item.Content {
			if part.Type == "output_text" || part.Type == "text" {
				sb.WriteString(part.Text)
			}
		}
	}
	if sb.Len() == 0 {
		return "", st, fmt.Errorf("空 output")
	}
	return sb.String(), st, nil
}

func callGemini(ctx context.Context, req TestRequest, image bool) (string, int, error) {
	base := strings.TrimRight(req.URL, "/")
	u := fmt.Sprintf("%s/v1beta/models/%s:generateContent?key=%s",
		base, url.PathEscape(req.Model), url.QueryEscape(req.SK))
	var out struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text       string `json:"text"`
					InlineData struct {
						MIMEType string `json:"mimeType"`
						Data     string `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	config := map[string]any{"maxOutputTokens": 1024}
	if image {
		config["responseModalities"] = []string{"IMAGE"}
	}
	st, err := doJSON(ctx, http.MethodPost, u, nil,
		map[string]any{
			"contents":         []map[string]any{{"parts": []map[string]string{{"text": req.Prompt}}}},
			"generationConfig": config,
		}, &out)
	if err != nil {
		return "", st, err
	}
	if len(out.Candidates) == 0 {
		return "", st, fmt.Errorf("空 candidates")
	}
	var sb strings.Builder
	for _, p := range out.Candidates[0].Content.Parts {
		if p.InlineData.Data != "" {
			mime := p.InlineData.MIMEType
			if mime == "" {
				mime = "image/png"
			}
			return "data:" + mime + ";base64," + p.InlineData.Data, st, nil
		}
		sb.WriteString(p.Text)
	}
	if image && sb.Len() == 0 {
		return "", st, fmt.Errorf("无图像数据")
	}
	return sb.String(), st, nil
}

func callImage(ctx context.Context, req TestRequest, endpoint string) (string, int, error) {
	u := openAIURL(req.URL, endpoint)
	var out struct {
		Data []struct {
			URL     string `json:"url"`
			B64JSON string `json:"b64_json"`
		} `json:"data"`
	}
	st, err := doJSON(ctx, http.MethodPost, u,
		map[string]string{"Authorization": "Bearer " + req.SK},
		map[string]any{"model": req.Model, "prompt": req.Prompt, "n": 1}, &out)
	if err != nil {
		return "", st, err
	}
	if len(out.Data) == 0 {
		return "", st, fmt.Errorf("空 data")
	}
	if out.Data[0].URL != "" {
		return out.Data[0].URL, st, nil
	}
	if out.Data[0].B64JSON != "" {
		return "data:image/png;base64," + out.Data[0].B64JSON, st, nil
	}
	return "", st, fmt.Errorf("无图像数据")
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "…[截断]"
}
