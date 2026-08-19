package upstream

import "encoding/json"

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
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	Key            string `json:"key"`
	Status         int    `json:"status"` // 1启用 2禁用 3过期 4耗尽
	Username       string `json:"username"`
	// DeptName 是令牌所属部门名。主站 Token.DeptName 是 gorm:"-" 的派生字段，
	// 仅管理员视图（buildMaskedTokenResponsesForAdmin）会按 dept_id 回填；
	// 令牌未挂部门或部门已删时为空。
	DeptName       string `json:"dept_name"`
	Group          string `json:"group"`
	RemainQuota    int64  `json:"remain_quota"`
	UsedQuota      int64  `json:"used_quota"`
	UnlimitedQuota bool   `json:"unlimited_quota"`
	ExpiredTime    int64  `json:"expired_time"` // -1 永不过期
	CreatedTime    int64  `json:"created_time"`
	AccessedTime   int64  `json:"accessed_time"`
	RPMLimit       int64  `json:"rpm_limit"`
	Remark         string `json:"remark"`
}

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
