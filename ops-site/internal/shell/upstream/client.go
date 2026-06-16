package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
)

// Client 是 Upstream 的 HTTP 实现，绑定单个 station 的 base_url + sk + uid。
type Client struct {
	station string
	baseURL string
	sk      string
	uid     int
	http    *http.Client
}

// NewClient 构造绑定 station 的上游客户端。httpClient 为 nil 时用 http.DefaultClient。
func NewClient(station, baseURL, sk string, uid int, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{station: station, baseURL: baseURL, sk: sk, uid: uid, http: httpClient}
}

type apiEnvelope struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// do 发请求并归一错误：非 2xx → classifyHTTP；success=false → upstream_error。
func (c *Client) do(ctx context.Context, method, path string, body any) (json.RawMessage, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("marshal body: %w", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, rdr)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.sk)
	req.Header.Set("New-Api-User", strconv.Itoa(c.uid))

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, &UpstreamError{Station: c.station, Code: "network", Msg: err.Error()}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, classifyHTTP(c.station, resp.StatusCode, string(raw))
	}
	var env apiEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, &UpstreamError{Station: c.station, Code: "decode", Msg: err.Error()}
	}
	if !env.Success {
		return nil, &UpstreamError{Station: c.station, Code: "upstream_error", Msg: env.Message}
	}
	return env.Data, nil
}

// SQLExec 执行模板化 SQL。
func (c *Client) SQLExec(ctx context.Context, name string, params map[string]any) (SQLResult, error) {
	data, err := c.do(ctx, http.MethodPost, "/api/sql/exec",
		map[string]any{"name": name, "params": params})
	if err != nil {
		return SQLResult{}, err
	}
	var res SQLResult
	if err := json.Unmarshal(data, &res); err != nil {
		return SQLResult{}, &UpstreamError{Station: c.station, Code: "decode", Msg: err.Error()}
	}
	return res, nil
}

// SQLQuery 执行只读裸 SQL（主站 /api/sql/query）。
func (c *Client) SQLQuery(ctx context.Context, sql string, maxRows int) (SQLResult, error) {
	data, err := c.do(ctx, http.MethodPost, "/api/sql/query",
		map[string]any{"sql": sql, "max_rows": maxRows})
	if err != nil {
		return SQLResult{}, err
	}
	var res SQLResult
	if err := json.Unmarshal(data, &res); err != nil {
		return SQLResult{}, &UpstreamError{Station: c.station, Code: "decode", Msg: err.Error()}
	}
	return res, nil
}

type channelUpdateBody struct {
	ID     int `json:"id"`
	Status int `json:"status"`
}

// DisableChannel 把渠道置为手动禁用（status=2），走 PUT /api/channel/。
func (c *Client) DisableChannel(ctx context.Context, channelID int) error {
	_, err := c.do(ctx, http.MethodPut, "/api/channel/",
		channelUpdateBody{ID: channelID, Status: 2})
	return err
}

// EnableChannel 把渠道恢复为启用（status=1），走 PUT /api/channel/。
func (c *Client) EnableChannel(ctx context.Context, channelID int) error {
	_, err := c.do(ctx, http.MethodPut, "/api/channel/",
		channelUpdateBody{ID: channelID, Status: 1})
	return err
}

// ChannelList 走 channels_list_all 模板取渠道列表，映射 SQLResult → []ChannelRow。
func (c *Client) ChannelList(ctx context.Context) ([]ChannelRow, error) {
	res, err := c.SQLExec(ctx, "channels_list_all", nil)
	if err != nil {
		return nil, err
	}
	idx := map[string]int{}
	for i, col := range res.Columns {
		idx[col] = i
	}
	rows := make([]ChannelRow, 0, len(res.Rows))
	for _, r := range res.Rows {
		rows = append(rows, ChannelRow{
			ID:     toInt(cell(r, idx, "id")),
			Name:   toStr(cell(r, idx, "name")),
			Status: toInt(cell(r, idx, "status")),
		})
	}
	return rows, nil
}

func cell(row []any, idx map[string]int, col string) any {
	if i, ok := idx[col]; ok && i < len(row) {
		return row[i]
	}
	return nil
}

func toInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	}
	return 0
}

func toStr(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// 编译期断言：Client 满足 Upstream 接口。
var _ Upstream = (*Client)(nil)
