package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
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

// GetSqlExecStatus 读 SqlExecEnabled / SqlExecGlobalAllowedIPs 两个 option（GET /api/option/）。
func (c *Client) GetSqlExecStatus(ctx context.Context) (SqlExecStatus, error) {
	data, err := c.do(ctx, http.MethodGet, "/api/option/", nil)
	if err != nil {
		return SqlExecStatus{}, err
	}
	var opts []struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if err := json.Unmarshal(data, &opts); err != nil {
		return SqlExecStatus{}, &UpstreamError{Station: c.station, Code: "decode", Msg: err.Error()}
	}
	var st SqlExecStatus
	st.WhitelistEmpty = true // 未出现该键时按空处理
	for _, o := range opts {
		switch o.Key {
		case "SqlExecEnabled":
			st.Enabled = o.Value == "true"
		case "SqlExecGlobalAllowedIPs":
			st.WhitelistEmpty = strings.TrimSpace(o.Value) == ""
		}
	}
	return st, nil
}

// SetSqlExecEnabled 改 SqlExecEnabled 总开关（PUT /api/option/）。
func (c *Client) SetSqlExecEnabled(ctx context.Context, enabled bool) error {
	_, err := c.do(ctx, http.MethodPut, "/api/option/",
		map[string]any{"key": "SqlExecEnabled", "value": enabled})
	return err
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

// channelListPageSize 是官方 GET /api/channel/ 的单页上限（主站 GetPageQuery 硬性 cap 100）。
const channelListPageSize = 100

// channelListMaxPages 是翻页上限保护（100*200=2 万渠道，实际远超需求）。
const channelListMaxPages = 200

// ChannelList 走官方 GET /api/channel/ 取全量渠道列表。
// 主站单页上限 100，故循环翻页直到取空或达上限保护，抹平分页。
func (c *Client) ChannelList(ctx context.Context) ([]ChannelRow, error) {
	var rows []ChannelRow
	for page := 1; page <= channelListMaxPages; page++ {
		path := fmt.Sprintf("/api/channel/?p=%d&page_size=%d", page, channelListPageSize)
		data, err := c.do(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}
		// GET /api/channel/ 返回 PageInfo：{items:[...], total:N, page, page_size}
		var pg struct {
			Items []struct {
				ID       int     `json:"id"`
				Name     string  `json:"name"`
				Type     int     `json:"type"`
				Status   int     `json:"status"`
				BaseURL  *string `json:"base_url"`
				Models   string  `json:"models"`
				Priority *int64  `json:"priority"`
			} `json:"items"`
		}
		if err := json.Unmarshal(data, &pg); err != nil {
			return nil, &UpstreamError{Station: c.station, Code: "decode", Msg: err.Error()}
		}
		for _, item := range pg.Items {
			row := ChannelRow{
				ID:     item.ID,
				Name:   item.Name,
				Type:   item.Type,
				Status: item.Status,
				Models: item.Models,
			}
			if item.BaseURL != nil {
				row.BaseURL = *item.BaseURL
			}
			if item.Priority != nil {
				row.Priority = *item.Priority
			}
			rows = append(rows, row)
		}
		// 本页不足一整页 → 已到末页，停止翻页。
		if len(pg.Items) < channelListPageSize {
			break
		}
	}
	return rows, nil
}

// DeleteLogs 走官方 DELETE /api/log/?target_timestamp= 删除历史日志，返回删除行数。
func (c *Client) DeleteLogs(ctx context.Context, targetSec int64) (int64, error) {
	path := fmt.Sprintf("/api/log/?target_timestamp=%d", targetSec)
	data, err := c.do(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return 0, err
	}
	var count int64
	if err := json.Unmarshal(data, &count); err != nil {
		return 0, &UpstreamError{Station: c.station, Code: "decode", Msg: err.Error()}
	}
	return count, nil
}

// logListPageSize 是官方 GET /api/log/ 单页上限（主站 GetPageQuery 硬性 cap 100）。
const logListPageSize = 100

// ErrorLogList 走官方 GET /api/log/?type=5 拉最近错误日志（type=5=LogTypeError）。
// 官方单页上限 100，故循环翻页直到收够 limit 条或翻到末页，抹平分页。
// 按 created_at DESC 返回（官方 GetAllLogs 固定 created_at desc, id desc）。
func (c *Client) ErrorLogList(ctx context.Context, channelID int, startSec int64, limit int) ([]LogRow, error) {
	if limit <= 0 {
		limit = logListPageSize
	}
	out := make([]LogRow, 0, limit)
	for page := 1; len(out) < limit; page++ {
		// 每页取 min(剩余需求, 单页上限)
		want := limit - len(out)
		if want > logListPageSize {
			want = logListPageSize
		}
		path := fmt.Sprintf("/api/log/?type=5&channel=%d&start_timestamp=%d&p=%d&page_size=%d",
			channelID, startSec, page, want)
		data, err := c.do(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}
		// GET /api/log/ 返回 PageInfo：{items:[Log...], total:N}
		var pg struct {
			Items []struct {
				ID          int64  `json:"id"`
				CreatedAt   int64  `json:"created_at"`
				ChannelID   int64  `json:"channel"` // Log.ChannelId json tag 是 "channel"
				ChannelName string `json:"channel_name"`
				Username    string `json:"username"`
				ModelName   string `json:"model_name"`
				Content     string `json:"content"`
				Other       string `json:"other"`
			} `json:"items"`
		}
		if err := json.Unmarshal(data, &pg); err != nil {
			return nil, &UpstreamError{Station: c.station, Code: "decode", Msg: err.Error()}
		}
		for _, it := range pg.Items {
			out = append(out, LogRow{
				ID:          it.ID,
				CreatedAt:   it.CreatedAt,
				ChannelID:   it.ChannelID,
				ChannelName: it.ChannelName,
				Username:    it.Username,
				ModelName:   it.ModelName,
				Content:     it.Content,
				Other:       it.Other,
			})
		}
		// 本页不足请求量 → 已到末页，停止。
		if len(pg.Items) < want {
			break
		}
	}
	return out, nil
}

// LogList 走官方 GET /api/log/ 拉分页日志（全类型全字段过滤）。
func (c *Client) LogList(ctx context.Context, f LogFilter, page, pageSize int) ([]LogRow, int64, error) {
	if pageSize <= 0 {
		pageSize = logListPageSize
	}
	if page < 1 {
		page = 1
	}

	// 构建查询参数
	var params []string
	if f.Type > 0 {
		params = append(params, fmt.Sprintf("type=%d", f.Type))
	}
	if f.StartSec > 0 {
		params = append(params, fmt.Sprintf("start_timestamp=%d", f.StartSec))
	}
	if f.EndSec > 0 {
		params = append(params, fmt.Sprintf("end_timestamp=%d", f.EndSec))
	}
	if f.ChannelID > 0 {
		params = append(params, fmt.Sprintf("channel=%d", f.ChannelID))
	}
	if f.Username != "" {
		params = append(params, fmt.Sprintf("username=%s", f.Username))
	}
	if f.TokenName != "" {
		params = append(params, fmt.Sprintf("token_name=%s", f.TokenName))
	}
	if f.ModelName != "" {
		params = append(params, fmt.Sprintf("model_name=%s", f.ModelName))
	}
	if f.Group != "" {
		params = append(params, fmt.Sprintf("group=%s", f.Group))
	}
	if f.RequestID != "" {
		params = append(params, fmt.Sprintf("request_id=%s", f.RequestID))
	}
	if f.UpstreamRequestID != "" {
		params = append(params, fmt.Sprintf("upstream_request_id=%s", f.UpstreamRequestID))
	}
	if f.StreamStatus != "" {
		params = append(params, fmt.Sprintf("stream_status=%s", f.StreamStatus))
	}

	params = append(params, fmt.Sprintf("p=%d", page))
	params = append(params, fmt.Sprintf("page_size=%d", pageSize))

	path := "/api/log/?" + strings.Join(params, "&")
	data, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, 0, err
	}

	// GET /api/log/ 返回 {items:[Log...], total:N}
	var pg struct {
		Items []struct {
			ID          int64  `json:"id"`
			CreatedAt   int64  `json:"created_at"`
			ChannelID   int64  `json:"channel"`
			ChannelName string `json:"channel_name"`
			Username    string `json:"username"`
			ModelName   string `json:"model_name"`
			Content     string `json:"content"`
			Other       string `json:"other"`
		} `json:"items"`
		Total int64 `json:"total"`
	}
	if err := json.Unmarshal(data, &pg); err != nil {
		return nil, 0, &UpstreamError{Station: c.station, Code: "decode", Msg: err.Error()}
	}

	out := make([]LogRow, len(pg.Items))
	for i, it := range pg.Items {
		out[i] = LogRow{
			ID:          it.ID,
			CreatedAt:   it.CreatedAt,
			ChannelID:   it.ChannelID,
			ChannelName: it.ChannelName,
			Username:    it.Username,
			ModelName:   it.ModelName,
			Content:     it.Content,
			Other:       it.Other,
		}
	}
	return out, pg.Total, nil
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
