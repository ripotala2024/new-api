package cctest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// maxErrorBodyBytes 限制读取错误响应体的长度：对方返回 HTML 错误页时
// 没必要把整页读进内存。
const maxErrorBodyBytes = 4 << 10

// APIError 是 cctest 返回的非 2xx 响应。
//
// 保留 StatusCode 是必需的：重启恢复要靠 404 区分"taskId 已失效"与
// "平台暂时不可用"，前者应当收尾，后者应当重试。
type APIError struct {
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("cctest 返回 %d: %s", e.StatusCode, e.Message)
}

// IsNotFound 表示任务不存在（已过期或 id 错误）。
func (e *APIError) IsNotFound() bool { return e.StatusCode == http.StatusNotFound }

// Client 是 cctest.ai 的 API 客户端。
type Client struct {
	baseURL string
	apiKey  string
	hc      *http.Client
}

// New 构造客户端。hc 为 nil 时用 http.DefaultClient；调用方应当注入带超时的
// client，并在测试中替换为桩服务器的 client。
func New(baseURL, apiKey string, hc *http.Client) *Client {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		hc:      hc,
	}
}

// StartCheck 发起一次检测，返回 taskId。**这一步会消耗 1 credit。**
func (c *Client) StartCheck(ctx context.Context, req CheckRequest) (string, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return "", fmt.Errorf("序列化检测请求: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.baseURL+"/api/v1/check", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("构造检测请求: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	c.setAuth(httpReq)

	resp, err := c.hc.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("发起检测: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", toAPIError(resp)
	}

	var out struct {
		TaskID string `json:"taskId"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", fmt.Errorf("解析检测响应: %w", err)
	}
	// 200 但无 taskId 等于没受理。放过它会让上层拿空 id 轮询到超时，
	// 而 credit 可能已经扣了。
	if out.TaskID == "" {
		return "", fmt.Errorf("cctest 返回 200 但未给出 taskId")
	}
	return out.TaskID, nil
}

// GetResult 查询任务结果。免费，可反复调用。
//
// 注意 HTTP 200 + status="error" 不是本方法的错误：那表示 cctest 正常完成了
// 检测并报告目标站有问题，调用方应当据此记录 target_error。只有传输失败或
// 非 2xx 才返回 error。
func (c *Client) GetResult(ctx context.Context, taskID string) (*CheckResult, error) {
	if strings.TrimSpace(taskID) == "" {
		return nil, fmt.Errorf("taskID 不能为空")
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.baseURL+"/api/v1/check/"+url.PathEscape(taskID), nil)
	if err != nil {
		return nil, fmt.Errorf("构造结果查询: %w", err)
	}
	c.setAuth(httpReq)

	resp, err := c.hc.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("查询检测结果: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, toAPIError(resp)
	}

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取检测结果: %w", err)
	}
	var result CheckResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("解析检测结果: %w", err)
	}
	return &result, nil
}

func (c *Client) setAuth(req *http.Request) {
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
}

// toAPIError 把非 2xx 响应转成 *APIError。
// cctest 的错误响应统一是 {"error":"..."} 单字段结构（已实测 401/400/404）；
// 响应体不是该形状时用状态码文本兜底。
func toAPIError(resp *http.Response) *APIError {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))

	var payload struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &payload); err == nil && payload.Error != "" {
		return &APIError{StatusCode: resp.StatusCode, Message: payload.Error}
	}
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		msg = resp.Status
	}
	return &APIError{StatusCode: resp.StatusCode, Message: msg}
}
