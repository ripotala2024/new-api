// Package upstream 是主站取数客户端，取数口径对齐 ops-site 的日志归集。
//
// 鉴权沿用主站管理员约定：Authorization: Bearer <sk> 加 New-Api-User: <uid>。
// 主站响应统一是 {success, message, data} 信封，do 负责剥壳并归一错误。
package upstream

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

// Client 是绑定单个站点的上游客户端。
type Client struct {
	station string
	baseURL string
	sk      string
	uid     int
	http    *http.Client
}

// New 构造客户端。
func New(station, baseURL, sk string, uid int) *Client {
	return &Client{
		station: station,
		baseURL: baseURL,
		sk:      sk,
		uid:     uid,
		http:    &http.Client{Timeout: 30 * time.Second},
	}
}

// 上游错误分类。CodeRateLimited 需单独区分：它可重试，上层据此走轻量提示
// 而非按故障处理。
const CodeRateLimited = "rate_limited"

// Error 是归一后的上游错误，Code 区分
// network/http/decode/upstream_error/rate_limited。
type Error struct {
	Station string
	Code    string
	Msg     string
}

// RateLimited 判断是否为限流。
func (e *Error) RateLimited() bool { return e.Code == CodeRateLimited }

func (e *Error) Error() string { return e.Station + ": " + e.Code + ": " + e.Msg }

// do 发 GET 并剥离主站信封。非 2xx 与 success=false 都转成 *Error。
func (c *Client) do(ctx context.Context, path string) (json.RawMessage, error) {
	raw, err := c.doRaw(ctx, path)
	if err != nil {
		return nil, err
	}
	var env struct {
		Success bool            `json:"success"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, &Error{Station: c.station, Code: "decode", Msg: err.Error()}
	}
	if !env.Success {
		return nil, &Error{Station: c.station, Code: "upstream_error", Msg: env.Message}
	}
	return env.Data, nil
}

// doRaw 发 GET 并返回完整响应体，只做传输层与 success 校验，不剥 data。
//
// 给那些把字段放在信封外的接口用（如 /api/user/:id/groups 的 order 与 data
// 平级）。绝大多数接口应当用 do —— 它剥掉 data 后调用方不必再套一层，
// 主站信封只剥一层是本项目的既有约定。
func (c *Client) doRaw(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return nil, &Error{Station: c.station, Code: "request", Msg: err.Error()}
	}
	req.Header.Set("Authorization", "Bearer "+c.sk)
	req.Header.Set("New-Api-User", strconv.Itoa(c.uid))
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, &Error{Station: c.station, Code: "network", Msg: err.Error()}
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, &Error{Station: c.station, Code: "network", Msg: err.Error()}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// 限流单独归类：主站的 SearchRateLimit / CriticalRateLimit 中间件对
		// 令牌搜索与日志接口都设了频次上限。它是可重试的瞬时状态，若混进
		// 通用 http 错误，上层会当作故障处理并展示成刺眼的报错。
		if resp.StatusCode == http.StatusTooManyRequests {
			return nil, &Error{Station: c.station, Code: CodeRateLimited, Msg: "请求过于频繁"}
		}
		msg := fmt.Sprintf("HTTP %d", resp.StatusCode)
		if len(raw) > 0 && len(raw) < 512 {
			msg += ": " + string(raw)
		}
		return nil, &Error{Station: c.station, Code: "http", Msg: msg}
	}

	// 只校验 success，不剥 data —— 剥壳交给 do。主站少数接口（如
	// /api/user/:id/groups 的 order）把字段放在 data 之外，剥掉就丢了。
	var env struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, &Error{Station: c.station, Code: "decode", Msg: err.Error()}
	}
	if !env.Success {
		return nil, &Error{Station: c.station, Code: "upstream_error", Msg: env.Message}
	}
	return raw, nil
}
