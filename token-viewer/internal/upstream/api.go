package upstream

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
)

// TokenSearch 走官方 GET /api/token/all/search 按密钥搜令牌（key 已脱敏）。
// 主站的 token 参数接受去掉 "sk-" 前缀的密钥体，做前缀匹配。
func (c *Client) TokenSearch(ctx context.Context, key string, page, pageSize int) ([]TokenRow, int64, error) {
	page, pageSize = normalizePage(page, pageSize)
	q := url.Values{}
	q.Set("token", key)
	q.Set("p", strconv.Itoa(page))
	q.Set("page_size", strconv.Itoa(pageSize))

	data, err := c.do(ctx, "/api/token/all/search?"+q.Encode())
	if err != nil {
		return nil, 0, err
	}
	return decodeTokenPage(c.station, data)
}

// LogList 走官方 GET /api/log/ 拉分页日志。page 从 1 起。
func (c *Client) LogList(ctx context.Context, f LogFilter, page, pageSize int) ([]LogRow, int64, error) {
	page, pageSize = normalizePage(page, pageSize)
	q := f.values()
	q.Set("p", strconv.Itoa(page))
	q.Set("page_size", strconv.Itoa(pageSize))

	data, err := c.do(ctx, "/api/log/?"+q.Encode())
	if err != nil {
		return nil, 0, err
	}
	var pg struct {
		Total int64    `json:"total"`
		Items []LogRow `json:"items"`
	}
	if err := json.Unmarshal(data, &pg); err != nil {
		return nil, 0, &Error{Station: c.station, Code: "decode", Msg: err.Error()}
	}
	return pg.Items, pg.Total, nil
}

// LogStat 走官方 GET /api/log/stat 拉聚合统计。
//
// do 已剥离主站信封，data 就是 {total,quota,...} 本体，不要再套一层 {data:...}，
// 否则永远解到零值（ops-site 曾因此让统计卡片全为 0）。
func (c *Client) LogStat(ctx context.Context, f LogFilter) (LogStatData, error) {
	data, err := c.do(ctx, "/api/log/stat?"+f.values().Encode())
	if err != nil {
		return LogStatData{}, err
	}
	var stat LogStatData
	if err := json.Unmarshal(data, &stat); err != nil {
		return LogStatData{}, &Error{Station: c.station, Code: "decode", Msg: err.Error()}
	}
	return stat, nil
}

// CurrencyConfig 走公开端点 GET /api/status 取计费展示配置。
// status 字段众多，只解析换算所需子集。
func (c *Client) CurrencyConfig(ctx context.Context) (CurrencyConfig, error) {
	data, err := c.do(ctx, "/api/status")
	if err != nil {
		return CurrencyConfig{}, err
	}
	var cfg CurrencyConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return CurrencyConfig{}, &Error{Station: c.station, Code: "decode", Msg: err.Error()}
	}
	return cfg, nil
}

// values 把过滤条件编码成官方 query。type=0 表全部，官方语义明确，始终带上。
func (f LogFilter) values() url.Values {
	q := url.Values{}
	q.Set("type", strconv.Itoa(f.Type))
	if f.StartSec > 0 {
		q.Set("start_timestamp", strconv.FormatInt(f.StartSec, 10))
	}
	if f.EndSec > 0 {
		q.Set("end_timestamp", strconv.FormatInt(f.EndSec, 10))
	}
	setNonEmpty(q, "token_name", f.TokenName)
	setNonEmpty(q, "username", f.Username)
	setNonEmpty(q, "model_name", modelNamePattern(f.ModelName))
	return q
}

// modelNamePattern 把用户输入的模型名转成主站能接受的模糊匹配式。
//
// 主站 model/log.go 的 applyExplicitLogTextFilter 只在值里含 % 时才走 LIKE，
// 否则是精确等值 —— 终端用户不知道要手敲 %，输入 "gpt" 查不到 "gpt-4o"。
// 这里替用户补上两侧 %，同时尊重主站 sanitizeLikePattern 的三条硬约束：
// 最多 2 个 %、不允许连续 %、去掉 % 后关键词至少 2 字符。
//
// 用户已自带 % 时原样透传，让「gpt%」这类前缀匹配仍然可用。
func modelNamePattern(name string) string {
	if name == "" {
		return ""
	}
	if strings.Contains(name, "%") {
		return name
	}
	// 太短的关键词加 % 会被主站以「关键词至少 2 字符」拒掉整个请求，
	// 退回精确匹配比让查询报错更可用。阈值按字节数判断，与主站
	// validateLikePattern 的 len(stripped) < 2 同口径。
	if len(name) < 2 {
		return name
	}
	return "%" + name + "%"
}

// decodeTokenPage 解令牌分页。主站可能回 {items,total} 或裸数组，两种都兼容。
func decodeTokenPage(station string, data json.RawMessage) ([]TokenRow, int64, error) {
	var pg struct {
		Total int64      `json:"total"`
		Items []TokenRow `json:"items"`
	}
	if err := json.Unmarshal(data, &pg); err == nil && pg.Items != nil {
		return pg.Items, pg.Total, nil
	}
	var rows []TokenRow
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, 0, &Error{Station: station, Code: "decode", Msg: err.Error()}
	}
	return rows, int64(len(rows)), nil
}

func normalizePage(page, pageSize int) (int, int) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	return page, pageSize
}

func setNonEmpty(q url.Values, key, val string) {
	if val != "" {
		q.Set(key, val)
	}
}
