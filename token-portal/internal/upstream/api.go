package upstream

import (
	"context"
	"encoding/json"
	"net/url"
	"sort"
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

// UserGroups 走官方 GET /api/user/{id}/groups 取指定用户的可用分组。
//
// 必须传令牌所有者的 uid，不是 TP_STATIONS 里配的管理员 uid：主站
// GetUserGroupsByAdmin 以「令牌所有者」推导 usable groups，与它自己的
// validateTokenGroups 校验口径一致。用管理员 uid 会拿到另一套分组，
// 令牌实际绑的分组可能不在其中，倍率与描述就全部缺失。
//
// 返回 map[分组名]元信息 与主站给出的展示顺序（order）。
func (c *Client) UserGroups(ctx context.Context, userID int) (map[string]GroupMeta, []string, error) {
	if userID <= 0 {
		return nil, nil, &Error{Station: c.station, Code: "request", Msg: "用户 id 无效"}
	}

	// order 与 data 平级，不在信封的 data 内，故这里要读原始响应体。
	raw, err := c.doRaw(ctx, "/api/user/"+strconv.Itoa(userID)+"/groups")
	if err != nil {
		return nil, nil, err
	}
	var body struct {
		Data  map[string]GroupMeta `json:"data"`
		Order []string             `json:"order"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, nil, &Error{Station: c.station, Code: "decode", Msg: err.Error()}
	}
	return body.Data, body.Order, nil
}

// GroupModels 拉全量可用模型并反转成「分组 → 模型清单」。
//
// 数据源是 GET /api/pricing，而不是 /api/models/。这个选择是踩过坑的：
//
// /api/models/ 是模型元数据表，主站 buildPricing 只收录「已在 models 表登记
// 且 status==1」的模型（见 model/pricing.go 里 meta.Status != 1 的 continue）。
// 渠道上实际配了、用户真能调通、但没登记元数据的模型全部不在其中。实测某站
// /api/models/ 只有 13 条，而 /api/pricing 有 105 条 —— 差的 90 多个模型
// 在渠道 abilities 里是启用状态。用 models 表建映射会让大量分组显示成
// 「0 个模型」，看起来像分组没配模型，实际是数据源缺了。
//
// /api/pricing 的 enable_groups 来自 abilities 表（渠道实际启用的分组×模型），
// 与路由真正的可用性同源，这才是「该分组能调什么」的权威答案。
//
// 关于分组过滤：主站 filterPricingByUsableGroups 按 New-API-User 头指定的用户
// 口径过滤。门户用管理员 SK，只能配管理员 uid（配他人 uid 会 401），拿到的是
// 管理员可用分组的超集。这里要的正是超集 —— 令牌自己的分组列表由
// UserGroups(tk.UserID) 单独取（那是令牌所有者口径，含 tag 映射），本方法只
// 负责提供「分组 → 模型」的查询底表，按名字取用即可。
//
// 因为口径是超集，调用方不能反过来用本方法的键集判断「用户能用哪些分组」。
func (c *Client) GroupModels(ctx context.Context) (map[string][]GroupModel, error) {
	byGroup := make(map[string][]GroupModel)
	// 同一模型可能在多条 pricing 里出现，按 分组+模型名 去重
	seen := make(map[string]bool)

	data, err := c.do(ctx, "/api/pricing")
	if err != nil {
		return nil, err
	}
	// pricing 是一次性全量返回，没有分页
	var rows []PricingRow
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, &Error{Station: c.station, Code: "decode", Msg: err.Error()}
	}

	for _, m := range rows {
		if m.ModelName == "" || len(m.EnableGroups) == 0 {
			continue
		}
		kind := m.ModelType()
		for _, g := range m.EnableGroups {
			key := g + "|" + m.ModelName
			if seen[key] {
				continue
			}
			seen[key] = true
			byGroup[g] = append(byGroup[g], GroupModel{Name: m.ModelName, Type: kind})
		}
	}

	// 模型名排序：主站按 id DESC 返回，翻页顺序对用户无意义，
	// 字典序至少让同系列模型相邻，两次查询结果也稳定。
	for g := range byGroup {
		sort.Slice(byGroup[g], func(i, j int) bool {
			return byGroup[g][i].Name < byGroup[g][j].Name
		})
	}
	return byGroup, nil
}

// GroupModel 是分组下的一个可用模型。
type GroupModel struct {
	Name string `json:"name"`
	Type string `json:"type"`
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
