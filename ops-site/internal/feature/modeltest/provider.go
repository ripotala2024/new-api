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
	URL    string
	SK     string
	Model  string
	Prompt string
	Answer string // 非空时做包含式判分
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

	var content, imgURL string
	var status int
	var err error
	switch providerOf(req.Model) {
	case "claude":
		content, status, err = callClaude(ctx, req)
	case "gemini":
		content, status, err = callGemini(ctx, req)
	case "image":
		imgURL, status, err = callImage(ctx, req)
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

func callOpenAI(ctx context.Context, req TestRequest) (string, int, error) {
	u := strings.TrimRight(req.URL, "/") + "/chat/completions"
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

func callGemini(ctx context.Context, req TestRequest) (string, int, error) {
	base := strings.TrimRight(req.URL, "/")
	u := fmt.Sprintf("%s/v1beta/models/%s:generateContent?key=%s",
		base, url.PathEscape(req.Model), url.QueryEscape(req.SK))
	var out struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	st, err := doJSON(ctx, http.MethodPost, u, nil,
		map[string]any{
			"contents":         []map[string]any{{"parts": []map[string]string{{"text": req.Prompt}}}},
			"generationConfig": map[string]any{"maxOutputTokens": 1024},
		}, &out)
	if err != nil {
		return "", st, err
	}
	if len(out.Candidates) == 0 {
		return "", st, fmt.Errorf("空 candidates")
	}
	var sb strings.Builder
	for _, p := range out.Candidates[0].Content.Parts {
		sb.WriteString(p.Text)
	}
	return sb.String(), st, nil
}

func callImage(ctx context.Context, req TestRequest) (string, int, error) {
	u := strings.TrimRight(req.URL, "/") + "/images/generations"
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
