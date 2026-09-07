package upstream

import (
	"encoding/json"
	"strings"
)

// LogFilter 承载官方 GET /api/log/ 的过滤条件。
// 零值语义：Type=0 全部类型；字符串空不过滤；时间戳 0 不设边界。
type LogFilter struct {
	Type      int   // 0全部 1充值 2消费 3管理 4系统 5错误
	StartSec  int64 // start_timestamp（秒）
	EndSec    int64 // end_timestamp（秒）
	TokenName string
	Username  string
	ModelName string
}

// LogRow 是日志的一行（官方 GET /api/log/ 返回对象的子集）。
type LogRow struct {
	ID               int64  `json:"id"`
	Type             int    `json:"type"`
	CreatedAt        int64  `json:"created_at"`
	TokenID          int64  `json:"token_id"`
	TokenName        string `json:"token_name"`
	Username         string `json:"username"`
	ModelName        string `json:"model_name"`
	Quota            int64  `json:"quota"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	UseTime          int64  `json:"use_time"`
	IsStream         bool   `json:"is_stream"`
	Group            string `json:"group"`
	Content          string `json:"content"`
	// Other 是主站写入的 JSON 文本，含倍率、缓存 token 等明细。
	// 原样透传，由上层按需解析（见 CacheTokens、CacheCreationTokens）。
	Other string `json:"other"`
}

// parseOther 解析主站 Other JSON。缺失或非法时返回 nil。
func (r LogRow) parseOther() map[string]any {
	if r.Other == "" {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(r.Other), &m); err != nil {
		return nil
	}
	return m
}

// otherNumber 从 Other 取数值键；主站经 JSON 往返多为 float64。
func (r LogRow) otherNumber(key string) (float64, bool) {
	m := r.parseOther()
	if m == nil {
		return 0, false
	}
	switch v := m[key].(type) {
	case float64:
		return v, true
	case int64:
		return float64(v), true
	case int:
		return float64(v), true
	default:
		return 0, false
	}
}

// CacheTokens 从 Other 里取命中缓存读的 token 数（主站键名 cache_tokens）。
//
// 该值是 prompt_tokens 中命中缓存的部分，不是额外增量 —— 主站
// service/text_quota.go 仅在 OpenRouter-Claude 计费分支才从 prompt_tokens
// 扣除它，常规链路两者是包含关系。
//
// Other 缺失、非法或无此键时返回 0。
func (r LogRow) CacheTokens() int64 {
	v, ok := r.otherNumber("cache_tokens")
	if !ok {
		return 0
	}
	return int64(v)
}

// CacheCreationTokens 从 Other 里取缓存写入的 token 数（主站键名
// cache_creation_tokens）。
//
// 与 CacheTokens（缓存读）是两笔独立用量：写入是首次建立缓存时的计费量，
// 主站 model/log_usage_lookup.go 也按这两个键分别还原。5m/1h 分档
// （cache_creation_tokens_5m / _1h）此处不拆，只取总量。
//
// Other 缺失、非法或无此键时返回 0。
func (r LogRow) CacheCreationTokens() int64 {
	v, ok := r.otherNumber("cache_creation_tokens")
	if !ok {
		return 0
	}
	return int64(v)
}

// FrtMs 从 Other 里取首字延迟（主站键名 frt，单位毫秒）。
//
// 仅流式且主站写入了 frt 时才有值；非流式或缺失返回 0。
// 前端展示时：流式用此值，非流式显示 —。
func (r LogRow) FrtMs() int64 {
	if !r.IsStream {
		return 0
	}
	v, ok := r.otherNumber("frt")
	if !ok || v <= 0 {
		return 0
	}
	return int64(v)
}

// LogStatData 是官方 GET /api/log/stat 的聚合统计。
type LogStatData struct {
	Quota        float64 `json:"quota"`
	Rpm          float64 `json:"rpm"`
	Tpm          float64 `json:"tpm"`
	UseTimeAvg   float64 `json:"use_time_avg"`
	UseTimeP95   float64 `json:"use_time_p95"`
	FrtAvg       float64 `json:"frt_avg"`
	FrtP95       float64 `json:"frt_p95"`
	Total        int64   `json:"total"`
	SuccessCount int64   `json:"success_count"`
	FailedCount  int64   `json:"failed_count"`
}

// TokenRow 是令牌的一行（官方 GET /api/token/all/search 返回对象的子集，key 已脱敏）。
type TokenRow struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Key      string `json:"key"`
	Status   int    `json:"status"` // 1启用 2禁用 3过期 4耗尽
	Username string `json:"username"`
	// UserID 是令牌所有者。查分组倍率必须以所有者为口径（主站
	// GetUserGroupsByAdmin 的注释写明了这点），用管理员自己的 uid 会拿到
	// 另一套可用分组，与令牌实际能路由到的分组不一致。
	UserID int `json:"user_id"`
	// DeptName 是令牌所属部门名。主站 Token.DeptName 是 gorm:"-" 的派生字段，
	// 仅管理员视图（buildMaskedTokenResponsesForAdmin）会按 dept_id 回填；
	// 令牌未挂部门或部门已删时为空。
	DeptName string `json:"dept_name"`
	Group    string `json:"group"`
	// Groups 是主站写入的有序分组 JSON 数组文本，顺序即路由优先级。
	// 主站 Token.NormalizeGroups 保证非空时 groups[0] == Group。
	// 原样透传，由 GroupsList 解析。
	Groups string `json:"groups"`
	// SmartRouteEnabled 智能路由：true 表示组内渠道耗尽后可跨到下一个支持该
	// 模型的分组降级重试；false 表示锁定首个匹配分组，组内耗尽即报错。
	SmartRouteEnabled bool `json:"smart_route_enabled"`
	// CrossGroupRetry 跨分组重试，仅 Group == "auto" 时有效。
	CrossGroupRetry bool `json:"cross_group_retry"`
	// ModelLimitsEnabled / ModelLimits 是令牌级模型白名单（逗号分隔）。
	// 启用时令牌只能调用名单内的模型，与分组可用模型是交集关系。
	ModelLimitsEnabled bool   `json:"model_limits_enabled"`
	ModelLimits        string `json:"model_limits"`
	RemainQuota        int64  `json:"remain_quota"`
	UsedQuota          int64  `json:"used_quota"`
	UnlimitedQuota     bool   `json:"unlimited_quota"`
	ExpiredTime        int64  `json:"expired_time"` // -1 永不过期
	CreatedTime        int64  `json:"created_time"`
	AccessedTime       int64  `json:"accessed_time"`
	RPMLimit           int64  `json:"rpm_limit"`
	Remark             string `json:"remark"`
}

// GroupAuto 是主站的自动路由分组名。Group == GroupAuto 时不看 Groups 列表，
// 由主站按用户可用分组自动择优（见主站 service/channel_select.go）。
const GroupAuto = "auto"

// GroupsList 解析 Groups JSON 数组，返回有序分组名。
//
// 口径对齐主站 Token.GetGroupsList + NormalizeGroups：保序去重剔空，且
// Group 非空但不在数组内时补到首位 —— 存量数据可能早于
// migrateTokenGroupsFirstGroup 迁移，Groups 为空而 Group 有值。
//
// Group == "auto" 时返回空切片：自动路由不走令牌分组列表，列出来会误导。
func (r TokenRow) GroupsList() []string {
	if r.Group == GroupAuto {
		return nil
	}

	var raw []string
	if r.Groups != "" {
		if err := json.Unmarshal([]byte(r.Groups), &raw); err != nil {
			raw = nil
		}
	}

	ordered := make([]string, 0, len(raw)+1)
	seen := make(map[string]bool, len(raw)+1)
	for _, g := range raw {
		if g == "" || seen[g] {
			continue
		}
		seen[g] = true
		ordered = append(ordered, g)
	}
	if r.Group != "" && !seen[r.Group] {
		ordered = append([]string{r.Group}, ordered...)
	}
	return ordered
}

// ModelLimitsList 解析令牌级模型白名单。未启用或为空时返回 nil。
// 返回空切片而非 nil：本方法的结果会直接进 JSON 响应，nil 会序列化成
// null，前端读 .length 即崩。未启用白名单是绝大多数令牌的常态，
// 不能让它产出一个需要调用方额外判空的值。
func (r TokenRow) ModelLimitsList() []string {
	if !r.ModelLimitsEnabled || r.ModelLimits == "" {
		return []string{}
	}
	parts := strings.Split(r.ModelLimits, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// GroupMeta 是单个分组的展示信息（官方 GET /api/user/:id/groups 的 data 值）。
//
// Ratio 是 any：主站对普通分组回数字倍率，对 auto 分组回字符串「自动」。
type GroupMeta struct {
	Ratio       any    `json:"ratio"`
	Desc        string `json:"desc"`
	DisplayName string `json:"display_name"`
}

// RatioValue 返回数值倍率。字符串型（auto 的「自动」）或缺失时 ok=false。
func (m GroupMeta) RatioValue() (float64, bool) {
	switch v := m.Ratio.(type) {
	case float64:
		return v, true
	case int64:
		return float64(v), true
	case int:
		return float64(v), true
	default:
		return 0, false
	}
}

// PricingRow 是 GET /api/pricing 的一条模型定价（只取门户用到的字段）。
//
// 与 ModelMetaRow 的区别是数据源：本类型背后是 abilities 表（渠道实际启用的
// 分组×模型），能反映真实可路由范围；ModelMetaRow 背后是 models 元数据表，
// 只含已登记的模型。详见 GroupModels 的说明。
type PricingRow struct {
	ModelName    string   `json:"model_name"`
	EnableGroups []string `json:"enable_groups"`
	// SupportedEndpointTypes 是端点类型数组，如 ["anthropic","openai"]。
	// 用于推断模型类型（对话/向量/生图）。
	SupportedEndpointTypes []string `json:"supported_endpoint_types"`
}

// ModelType 按端点类型推断模型类型，无法判断时归为对话（占绝大多数）。
//
// 端点常量对齐主站 constant/endpoint_type.go。绝大多数模型都带 openai 端点，
// 故只认 embeddings / image-generation 这两个有区分度的，其余归对话。
func (p PricingRow) ModelType() string {
	for _, et := range p.SupportedEndpointTypes {
		switch et {
		case "embeddings":
			return ModelTypeEmbedding
		case "image-generation":
			return ModelTypeImage
		}
	}
	return ModelTypeChat
}

// 模型类型。原型按对话/向量/生图三类给模型胶囊分组，这里用端点反推。
const (
	ModelTypeChat      = "chat"
	ModelTypeEmbedding = "embedding"
	ModelTypeImage     = "image"
)

// CurrencyConfig 是主站 GET /api/status 的计费展示配置子集，字段含义与主站前端
// web/default/src/lib/currency.ts 的 getCurrencyDisplay 一致：
//
//	显示值 = quota / QuotaPerUnit * 汇率
//
// 符号与汇率由 QuotaDisplayType 决定：USD→1/$，CNY→USDExchangeRate/¥，
// TOKENS→不换算直接显示整数，CUSTOM→自定义汇率与符号。
type CurrencyConfig struct {
	QuotaPerUnit               float64 `json:"quota_per_unit"`
	QuotaDisplayType           string  `json:"quota_display_type"`
	USDExchangeRate            float64 `json:"usd_exchange_rate"`
	CustomCurrencySymbol       string  `json:"custom_currency_symbol"`
	CustomCurrencyExchangeRate float64 `json:"custom_currency_exchange_rate"`
}

// 主站 quota_display_type 取值。
const (
	QuotaDisplayUSD    = "USD"
	QuotaDisplayCNY    = "CNY"
	QuotaDisplayTokens = "TOKENS"
	QuotaDisplayCustom = "CUSTOM"
)

// defaultQuotaPerUnit 是主站 QuotaPerUnit 缺省值（500000 quota = 1 美元）。
const defaultQuotaPerUnit = 500000.0

// DisplayScale 返回把 quota 换算成显示金额的除数与符号：显示值 = quota / scale。
// TOKENS 模式不换算，返回 scale=1、符号空。这是唯一的换算入口，保证与业务站一致。
func (c CurrencyConfig) DisplayScale() (scale float64, symbol string, isTokens bool) {
	perUnit := c.QuotaPerUnit
	if perUnit <= 0 {
		perUnit = defaultQuotaPerUnit
	}
	switch c.QuotaDisplayType {
	case QuotaDisplayTokens:
		return 1, "", true
	case QuotaDisplayCNY:
		rate := c.USDExchangeRate
		if rate <= 0 {
			rate = 1
		}
		return perUnit / rate, "¥", false
	case QuotaDisplayCustom:
		rate := c.CustomCurrencyExchangeRate
		if rate <= 0 {
			rate = 1
		}
		sym := c.CustomCurrencySymbol
		if sym == "" {
			sym = "¤"
		}
		return perUnit / rate, sym, false
	default: // USD 及未知/缺省：汇率 1
		return perUnit, "$", false
	}
}

// QuotaToDisplay 把 quota 原始整数换算成显示金额。TOKENS 模式原样返回。
func (c CurrencyConfig) QuotaToDisplay(quota int64) float64 {
	scale, _, isTokens := c.DisplayScale()
	if isTokens {
		return float64(quota)
	}
	return float64(quota) / scale
}
