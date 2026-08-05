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

// Error 是归一后的上游错误，Code 区分 network/http/decode/upstream_error。
type Error struct {
	Station string
	Code    string
	Msg     string
}

func (e *Error) Error() string { return e.Station + ": " + e.Code + ": " + e.Msg }

// do 发 GET 并剥离主站信封。非 2xx 与 success=false 都转成 *Error。
func (c *Client) do(ctx context.Context, path string) (json.RawMessage, error) {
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
		msg := fmt.Sprintf("HTTP %d", resp.StatusCode)
		if len(raw) > 0 && len(raw) < 512 {
			msg += ": " + string(raw)
		}
		return nil, &Error{Station: c.station, Code: "http", Msg: msg}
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
