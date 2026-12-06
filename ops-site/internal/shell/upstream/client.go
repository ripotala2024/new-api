package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
			st.Whitelist = o.Value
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

// SetSqlExecWhitelist 改 SqlExecGlobalAllowedIPs 全局 IP 白名单（PUT /api/option/）。
func (c *Client) SetSqlExecWhitelist(ctx context.Context, csv string) error {
	_, err := c.do(ctx, http.MethodPut, "/api/option/",
		map[string]any{"key": "SqlExecGlobalAllowedIPs", "value": csv})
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

// setChannelStatus uses the dedicated channel:operate route on both the
// current private main and the November candidate. Never broaden permissions
// or fall back to editing channel configuration to perform an operational action.
func (c *Client) setChannelStatus(ctx context.Context, channelID, status int) error {
	if channelID <= 0 {
		return &UpstreamError{Station: c.station, Code: "invalid_channel_id", Msg: "invalid channel ID"}
	}
	path := fmt.Sprintf("/api/channel/%d", channelID)
	safe := *c
	httpClient := *c.http
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	safe.http = &httpClient
	data, err := safe.do(ctx, http.MethodPost, path+"/status", map[string]int{"status": status})
	if err != nil {
		return err
	}
	var changed *bool
	if json.Unmarshal(data, &changed) != nil || changed == nil {
		return &UpstreamError{Station: c.station, Code: "channel_status_unconfirmed", Msg: "source did not confirm channel status"}
	}
	if *changed {
		return nil
	}
	// The source returns false for both an already-matching status and a
	// failed/no-op update. Read the exact channel once, never retry the write.
	data, err = safe.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return &UpstreamError{Station: c.station, Code: "channel_status_unconfirmed", Msg: "source did not confirm channel status"}
	}
	var row struct {
		ID int `json:"id"`
		Status int `json:"status"`
	}
	if json.Unmarshal(data, &row) != nil || row.ID != channelID || row.Status != status {
		return &UpstreamError{Station: c.station, Code: "channel_status_unconfirmed", Msg: "source channel status does not match the requested state"}
	}
	return nil
}

// DisableChannel uses POST /api/channel/:id/status (manual disable).
func (c *Client) DisableChannel(ctx context.Context, channelID int) error {
	return c.setChannelStatus(ctx, channelID, 2)
}

// EnableChannel uses POST /api/channel/:id/status (enable).
func (c *Client) EnableChannel(ctx context.Context, channelID int) error {
	return c.setChannelStatus(ctx, channelID, 1)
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
				Group    string  `json:"group"`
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
				Group:  item.Group,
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

// LogBatchMaxSize 是 POST /api/log/batch 单次可投递的条数上限，与主站
// model.LogBatchMaxSize 对齐；超过该值主站会整批拒绝。
const LogBatchMaxSize = 1000

// logBatchItem 是 POST /api/log/batch 的单条请求体，字段名与主站 dto.LogBatchItem 对齐。
// 不含 id（目标库自增）与 channel_name（主站只读投影列，由 channel 表反查）。
type logBatchItem struct {
	// SourceID 是该日志在源站的主键，与 site 共同构成目标站的幂等键。
	// 为 0 时目标站回落到 (site, request_id) 去重——那会让重试链上共用
	// 同一 request_id 的多行只落地一行，故仅在源站 ID 不可信时才置 0。
	SourceID          int64  `json:"source_id,omitempty"`
	UserID            int64  `json:"user_id"`
	CreatedAt         int64  `json:"created_at"`
	Type              int    `json:"type"`
	Content           string `json:"content"`
	Username          string `json:"username"`
	TokenName         string `json:"token_name"`
	ModelName         string `json:"model_name"`
	Quota             int64  `json:"quota"`
	PromptTokens      int64  `json:"prompt_tokens"`
	CompletionTokens  int64  `json:"completion_tokens"`
	UseTime           int64  `json:"use_time"`
	IsStream          bool   `json:"is_stream"`
	ChannelID         int64  `json:"channel"`
	TokenID           int64  `json:"token_id"`
	Group             string `json:"group"`
	IP                string `json:"ip"`
	RequestID         string `json:"request_id"`
	UpstreamRequestID string `json:"upstream_request_id"`
	Other             string `json:"other"`
	Site              string `json:"site"`
}

// LogBatchInsert 走 POST /api/log/batch 把归档日志写入目标站（需 root SK）。
//
// 主站按 (site, request_id) 幂等：同步侧用重叠时间窗口重复投递以保证不漏，
// 故返回的 skipped > 0 是正常态而非异常。单次超过 LogBatchMaxSize 条主站会整批拒绝，
// 调用方需自行分批。
func (c *Client) LogBatchInsert(ctx context.Context, rows []LogRow) (inserted int, skipped int, err error) {
	if len(rows) == 0 {
		return 0, 0, nil
	}
	items := make([]logBatchItem, 0, len(rows))
	for _, r := range rows {
		// 源站 ID 为展示序号时不投递：ClickHouse 日志库无自增主键，列表接口返回的是
		// 按页连续的序号，跨页会碰撞。此时目标站回落 request_id 去重。
		sourceID := r.ID
		if r.IDIsDisplayOnly {
			sourceID = 0
		}
		items = append(items, logBatchItem{
			SourceID: sourceID,
			UserID:   r.UserID, CreatedAt: r.CreatedAt, Type: r.Type, Content: r.Content,
			Username: r.Username, TokenName: r.TokenName, ModelName: r.ModelName,
			Quota: r.Quota, PromptTokens: r.PromptTokens, CompletionTokens: r.CompletionTokens,
			UseTime: r.UseTime, IsStream: r.IsStream, ChannelID: r.ChannelID, TokenID: r.TokenID,
			Group: r.Group, IP: r.IP, RequestID: r.RequestID,
			UpstreamRequestID: r.UpstreamRequestID, Other: r.Other, Site: r.Site,
		})
	}
	body := struct {
		Logs []logBatchItem `json:"logs"`
	}{Logs: items}

	data, err := c.do(ctx, http.MethodPost, "/api/log/batch", body)
	if err != nil {
		return 0, 0, err
	}
	var res struct {
		Inserted int `json:"inserted"`
		Skipped  int `json:"skipped"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return 0, 0, &UpstreamError{Station: c.station, Code: "decode", Msg: err.Error()}
	}
	return res.Inserted, res.Skipped, nil
}

// tokenListPageSize 是官方 GET /api/token/ 单页上限（主站 GetPageQuery 硬 cap 100）。
const tokenListPageSize = 100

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

// LogList 走 GET /api/log/ 拉分页日志，仅拼接非零过滤字段。返回该页行 + total。
func (c *Client) LogList(ctx context.Context, f LogFilter, page, pageSize int) ([]LogRow, int64, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = logListPageSize
	}
	q := url.Values{}
	q.Set("type", strconv.Itoa(f.Type)) // type=0 表全部，官方语义明确，始终带
	q.Set("p", strconv.Itoa(page))
	q.Set("page_size", strconv.Itoa(pageSize))
	if f.StartSec > 0 {
		q.Set("start_timestamp", strconv.FormatInt(f.StartSec, 10))
	}
	if f.EndSec > 0 {
		q.Set("end_timestamp", strconv.FormatInt(f.EndSec, 10))
	}
	if f.ChannelID > 0 {
		q.Set("channel", strconv.Itoa(f.ChannelID))
	}
	setNonEmpty(q, "username", f.Username)
	setNonEmpty(q, "token_name", f.TokenName)
	setNonEmpty(q, "model_name", f.ModelName)
	setNonEmpty(q, "group", f.Group)
	setNonEmpty(q, "request_id", f.RequestID)
	setNonEmpty(q, "upstream_request_id", f.UpstreamRequestID)
	setNonEmpty(q, "stream_status", f.StreamStatus)

	data, err := c.do(ctx, http.MethodGet, "/api/log/?"+q.Encode(), nil)
	if err != nil {
		return nil, 0, err
	}
	var pg struct {
		Total int64 `json:"total"`
		Items []struct {
			ID                int64  `json:"id"`
			Type              int    `json:"type"`
			CreatedAt         int64  `json:"created_at"`
			ChannelID         int64  `json:"channel"`
			ChannelName       string `json:"channel_name"`
			Username          string `json:"username"`
			TokenName         string `json:"token_name"`
			TokenID           int64  `json:"token_id"`
			ModelName         string `json:"model_name"`
			Quota             int64  `json:"quota"`
			PromptTokens      int64  `json:"prompt_tokens"`
			CompletionTokens  int64  `json:"completion_tokens"`
			UseTime           int64  `json:"use_time"`
			IsStream          bool   `json:"is_stream"`
			Group             string `json:"group"`
			IP                string `json:"ip"`
			RequestID         string `json:"request_id"`
			UpstreamRequestID string `json:"upstream_request_id"`
			Content           string `json:"content"`
			Other             string `json:"other"`
			UserID            int64  `json:"user_id"`
			Site              string `json:"site"`
			IDIsDisplayOnly   bool   `json:"id_is_display_only"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &pg); err != nil {
		return nil, 0, &UpstreamError{Station: c.station, Code: "decode", Msg: err.Error()}
	}
	out := make([]LogRow, 0, len(pg.Items))
	for _, it := range pg.Items {
		out = append(out, LogRow{
			ID: it.ID, Type: it.Type, CreatedAt: it.CreatedAt, ChannelID: it.ChannelID,
			ChannelName: it.ChannelName, Username: it.Username,
			TokenName: it.TokenName, TokenID: it.TokenID, ModelName: it.ModelName,
			Quota: it.Quota, PromptTokens: it.PromptTokens, CompletionTokens: it.CompletionTokens,
			UseTime: it.UseTime, IsStream: it.IsStream, Group: it.Group, IP: it.IP,
			RequestID: it.RequestID, UpstreamRequestID: it.UpstreamRequestID,
			Content: it.Content, Other: it.Other,
			UserID: it.UserID, Site: it.Site,
			IDIsDisplayOnly: it.IDIsDisplayOnly,
		})
	}
	return out, pg.Total, nil
}

// LogStat 走官方 GET /api/log/stat 拉聚合统计，复用 LogFilter 过滤条件。
func (c *Client) LogStat(ctx context.Context, f LogFilter) (LogStatData, error) {
	q := url.Values{}
	q.Set("type", strconv.Itoa(f.Type))
	if f.StartSec > 0 {
		q.Set("start_timestamp", strconv.FormatInt(f.StartSec, 10))
	}
	if f.EndSec > 0 {
		q.Set("end_timestamp", strconv.FormatInt(f.EndSec, 10))
	}
	if f.ChannelID > 0 {
		q.Set("channel", strconv.Itoa(f.ChannelID))
	}
	setNonEmpty(q, "username", f.Username)
	setNonEmpty(q, "token_name", f.TokenName)
	setNonEmpty(q, "model_name", f.ModelName)
	setNonEmpty(q, "group", f.Group)
	setNonEmpty(q, "stream_status", f.StreamStatus)

	data, err := c.do(ctx, http.MethodGet, "/api/log/stat?"+q.Encode(), nil)
	if err != nil {
		return LogStatData{}, err
	}
	// c.do 已剥离主站响应外层 envelope，返回的是 data 字段本体
	// （{total,quota,...}），此处直接解析成 LogStatData，切勿再套一层
	// {data:...}，否则永远解到零值（曾导致统计卡片全 0）。
	var stat LogStatData
	if err := json.Unmarshal(data, &stat); err != nil {
		return LogStatData{}, &UpstreamError{Station: c.station, Code: "decode", Msg: err.Error()}
	}
	return stat, nil
}

// CurrencyConfig 走公开端点 GET /api/status，提取 quota_per_unit 与 usd_exchange_rate
// 两个计费展示字段，供前端把额度换算成人民币。status 返回字段众多，此处只解析所需子集。
func (c *Client) CurrencyConfig(ctx context.Context) (CurrencyConfig, error) {
	data, err := c.do(ctx, http.MethodGet, "/api/status", nil)
	if err != nil {
		return CurrencyConfig{}, err
	}
	var cfg CurrencyConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return CurrencyConfig{}, &UpstreamError{Station: c.station, Code: "decode", Msg: err.Error()}
	}
	return cfg, nil
}

// TokenList 走 GET /api/token/all 拉分页令牌（管理员全站视图，key 已脱敏）。
func (c *Client) TokenList(ctx context.Context, page, pageSize int) ([]TokenRow, int64, error) {
	page, pageSize = normalizePage(page, pageSize)
	path := fmt.Sprintf("/api/token/all?p=%d&page_size=%d", page, pageSize)
	data, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, 0, err
	}
	return decodeTokenPage(c.station, data)
}

// TokenSearch 走 GET /api/token/all/search 多维搜索令牌（key 已脱敏）。
func (c *Client) TokenSearch(ctx context.Context, f TokenFilter, page, pageSize int) ([]TokenRow, int64, error) {
	page, pageSize = normalizePage(page, pageSize)
	q := url.Values{}
	q.Set("p", strconv.Itoa(page))
	q.Set("page_size", strconv.Itoa(pageSize))
	setNonEmpty(q, "keyword", f.Keyword)
	setNonEmpty(q, "token", f.Token)
	setNonEmpty(q, "username", f.Username)
	setNonEmpty(q, "group", f.Group)
	if f.Status > 0 {
		q.Set("status", strconv.Itoa(f.Status))
	}
	data, err := c.do(ctx, http.MethodGet, "/api/token/all/search?"+q.Encode(), nil)
	if err != nil {
		return nil, 0, err
	}
	return decodeTokenPage(c.station, data)
}

// UserList 走 GET /api/user/ 拉分页用户（管理员全站视图）。
func (c *Client) UserList(ctx context.Context, page, pageSize int) ([]UserRow, int64, error) {
	page, pageSize = normalizePage(page, pageSize)
	path := fmt.Sprintf("/api/user/?p=%d&page_size=%d", page, pageSize)
	data, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, 0, err
	}
	return decodeUserPage(c.station, data)
}

// UserSearch 走 GET /api/user/search 多维搜索用户。
// Role/Status 为 0 时不传参：主站用 c.Query("role")!="" 判断是否过滤，传 0 会被解析成
// role=0 这一不存在的角色而查空，故必须省略。
func (c *Client) UserSearch(ctx context.Context, f UserFilter, page, pageSize int) ([]UserRow, int64, error) {
	page, pageSize = normalizePage(page, pageSize)
	q := url.Values{}
	q.Set("p", strconv.Itoa(page))
	q.Set("page_size", strconv.Itoa(pageSize))
	setNonEmpty(q, "keyword", f.Keyword)
	setNonEmpty(q, "group", f.Group)
	if f.Role > 0 {
		q.Set("role", strconv.Itoa(f.Role))
	}
	if f.Status > 0 {
		q.Set("status", strconv.Itoa(f.Status))
	}
	data, err := c.do(ctx, http.MethodGet, "/api/user/search?"+q.Encode(), nil)
	if err != nil {
		return nil, 0, err
	}
	return decodeUserPage(c.station, data)
}

// normalizePage 把 page/pageSize 收敛到主站可接受区间（page 从 1 起，单页不超过 cap）。
func normalizePage(page, pageSize int) (int, int) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > tokenListPageSize {
		pageSize = tokenListPageSize
	}
	return page, pageSize
}

// decodeUserPage 解析主站用户 PageInfo（{items,total}），归一化为 UserRow。
// 主站 User.Quota/UsedQuota/RequestCount 为 int，此处统一提升为 int64 便于额度换算。
func decodeUserPage(station string, data json.RawMessage) ([]UserRow, int64, error) {
	var pg struct {
		Total int64 `json:"total"`
		Items []struct {
			ID           int64  `json:"id"`
			Username     string `json:"username"`
			DisplayName  string `json:"display_name"`
			Role         int    `json:"role"`
			Status       int    `json:"status"`
			Email        string `json:"email"`
			Group        string `json:"group"`
			Quota        int64  `json:"quota"`
			UsedQuota    int64  `json:"used_quota"`
			RequestCount int64  `json:"request_count"`
			Remark       string `json:"remark"`
			CreatedAt    int64  `json:"created_at"`
			LastLoginAt  int64  `json:"last_login_at"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &pg); err != nil {
		return nil, 0, &UpstreamError{Station: station, Code: "decode", Msg: err.Error()}
	}
	out := make([]UserRow, 0, len(pg.Items))
	for _, it := range pg.Items {
		out = append(out, UserRow{
			ID: it.ID, Username: it.Username, DisplayName: it.DisplayName,
			Role: it.Role, Status: it.Status, Email: it.Email, Group: it.Group,
			Quota: it.Quota, UsedQuota: it.UsedQuota, RequestCount: it.RequestCount,
			Remark: it.Remark, CreatedAt: it.CreatedAt, LastLoginAt: it.LastLoginAt,
		})
	}
	return out, pg.Total, nil
}

// decodeTokenPage 解析主站令牌 PageInfo（{items,total}），归一化为 TokenRow。
// allow_ips 主站为 *string，nil 归空。
// 补齐 groups / smart_route_enabled 等字段以支持覆写回填（不补会打成零值，破坏多分组路由）。
func decodeTokenPage(station string, data json.RawMessage) ([]TokenRow, int64, error) {
	var pg struct {
		Total int64 `json:"total"`
		Items []struct {
			ID                  int64   `json:"id"`
			Name                string  `json:"name"`
			Key                 string  `json:"key"`
			Status              int     `json:"status"`
			Username            string  `json:"username"`
			Group               string  `json:"group"`
			RemainQuota         int64   `json:"remain_quota"`
			UsedQuota           int64   `json:"used_quota"`
			UnlimitedQuota      bool    `json:"unlimited_quota"`
			ExpiredTime         int64   `json:"expired_time"`
			CreatedTime         int64   `json:"created_time"`
			AccessedTime        int64   `json:"accessed_time"`
			RPMLimit            int64   `json:"rpm_limit"`
			ModelLimitsEnabled  bool    `json:"model_limits_enabled"`
			ModelLimits         string  `json:"model_limits"`
			AllowIps            *string `json:"allow_ips"`
			Remark              string  `json:"remark"`
			DeptName            string  `json:"dept_name"`
			Groups              string  `json:"groups"`
			SmartRouteEnabled   bool    `json:"smart_route_enabled"`
			CrossGroupRetry     bool    `json:"cross_group_retry"`
			ChannelRouteEnabled bool    `json:"channel_route_enabled"`
			ChannelRouteID      int64   `json:"channel_route_id"`
			DeptID              int64   `json:"dept_id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &pg); err != nil {
		return nil, 0, &UpstreamError{Station: station, Code: "decode", Msg: err.Error()}
	}
	out := make([]TokenRow, 0, len(pg.Items))
	for _, it := range pg.Items {
		row := TokenRow{
			ID: it.ID, Name: it.Name, Key: it.Key, Status: it.Status,
			Username: it.Username, Group: it.Group,
			RemainQuota: it.RemainQuota, UsedQuota: it.UsedQuota, UnlimitedQuota: it.UnlimitedQuota,
			ExpiredTime: it.ExpiredTime, CreatedTime: it.CreatedTime, AccessedTime: it.AccessedTime,
			RPMLimit: it.RPMLimit, ModelLimitsEnabled: it.ModelLimitsEnabled, ModelLimits: it.ModelLimits,
			Remark: it.Remark, DeptName: it.DeptName,
			Groups: it.Groups, SmartRouteEnabled: it.SmartRouteEnabled, CrossGroupRetry: it.CrossGroupRetry,
			ChannelRouteEnabled: it.ChannelRouteEnabled, ChannelRouteID: it.ChannelRouteID, DeptID: it.DeptID,
		}
		if it.AllowIps != nil {
			row.AllowIps = *it.AllowIps
		}
		out = append(out, row)
	}
	return out, pg.Total, nil
}

// TokenGetByID 按 ID 精确读取单个令牌。内部走 TokenSearch 翻页定位并精确匹配 ID。
// 未命中返回 UpstreamError{Code:"not_found"}。
func (c *Client) TokenGetByID(ctx context.Context, id int64) (TokenRow, error) {
	// TokenSearch normalizes page_size to at most tokenListPageSize.
	// Use the same size in our termination condition.
	const pageSize = tokenListPageSize
	for page := 1; page <= 10000; page++ {
		rows, total, err := c.TokenSearch(ctx, TokenFilter{}, page, pageSize)
		if err != nil {
			return TokenRow{}, err
		}
		for _, row := range rows {
			if row.ID == id {
				return row, nil
			}
		}
		if int64(page)*int64(pageSize) >= total {
			return TokenRow{}, &UpstreamError{
				Station: c.station,
				Code:    "not_found",
				Msg:     "token not found",
			}
		}
		if len(rows) < pageSize {
			return TokenRow{}, &UpstreamError{Station: c.station, Code: "pagination_incomplete", Msg: "incomplete token search page"}
		}
	}
	return TokenRow{}, &UpstreamError{Station: c.station, Code: "pagination_limit", Msg: "token search exceeds page limit"}
}

// AdjustTokenQuota uses the dedicated atomic delta endpoint. A token
// settings PUT must never substitute for it, even against older stations.
// A missing/ambiguous response is not permission to retry a financial write.
func (c *Client) AdjustTokenQuota(ctx context.Context, tokenID, delta int64) (TokenQuotaResult, error) {
	if tokenID <= 0 || delta == 0 || delta == -1<<63 {
		return TokenQuotaResult{}, &UpstreamError{Station: c.station, Code: "invalid_quota_adjustment", Msg: "invalid token ID or quota delta"}
	}
	mode, value := "add", delta
	if delta < 0 {
		mode, value = "subtract", -delta
	}
	// Do not follow redirects for a non-idempotent adjustment.
	safe := *c
	httpClient := *c.http
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	safe.http = &httpClient
	data, err := safe.do(ctx, http.MethodPost, fmt.Sprintf("/api/token/all/%d/quota", tokenID), map[string]any{
		"mode": mode, "value": value, "remark": "Ops token quota adjustment",
	})
	unconfirmed := func() (TokenQuotaResult, error) {
		return TokenQuotaResult{}, &UpstreamError{Station: c.station, Code: "quota_outcome_unconfirmed", Msg: "主站未确认额度调整结果，请刷新余额并核对主站审计，勿直接重试"}
	}
	if err != nil {
		if ue, ok := err.(*UpstreamError); ok {
			switch ue.Code {
			case "template_missing":
				return TokenQuotaResult{}, &UpstreamError{Station: c.station, Code: "quota_api_unavailable", Msg: "主站额度调整接口不可用，不允许回退到令牌编辑接口"}
			case "unauthorized", "access_token_scope_denied", "access_token_expired", "legacy_token_retired", "access_token_user_mismatch":
				// Stable authentication failures are known denials, not writes.
				return TokenQuotaResult{}, &UpstreamError{Station: c.station, Code: ue.Code, Msg: "主站鉴权拒绝额度调整，请检查站点凭据和权限"}
			}
		}
		return unconfirmed()
	}
	var receipt struct {
		Before *int64 `json:"before"`
		After  *int64 `json:"remain_quota"`
		Delta  *int64 `json:"delta"`
	}
	if json.Unmarshal(data, &receipt) != nil || receipt.Before == nil || receipt.After == nil || receipt.Delta == nil || *receipt.Delta != delta {
		return unconfirmed()
	}
	// Upstream observes before/after values separately from the SQL delta.
	// Concurrent traffic may change their difference; don't fabricate a balance.
	return TokenQuotaResult{Before: *receipt.Before, After: *receipt.After, Delta: *receipt.Delta}, nil
}

var _ TokenQuotaAPI = (*Client)(nil)

// setNonEmpty 仅在 val 非空时写入查询参数。
func setNonEmpty(q url.Values, key, val string) {
	if val != "" {
		q.Set(key, val)
	}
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
