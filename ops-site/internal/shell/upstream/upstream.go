// Package upstream 定义主站上游客户端契约。
//
// # API 优先原则
//
// 主站访问分两类：
//   - REST 方法（ChannelList、DeleteLogs 等）：走官方 REST API，优先使用。
//   - SQLExec / SQLQuery：仅用于官方 REST API 无法覆盖的场景（聚合统计、多维排行、
//     趋势序列、按 code 过滤错误日志、quota 清理等）。
//
// 新增主站读操作时，先确认官方是否有对应端点，有则必须走 REST，不得绕过走 SQLExec。
package upstream

import "context"

// Upstream 是按 station 取得的上游客户端。
type Upstream interface {
	// --- REST API 方法（官方端点，优先使用） ---

	// ChannelList 走 GET /api/channel/ 取全量渠道列表（分页自动抹平，上限 pageSize 条）。
	ChannelList(ctx context.Context) ([]ChannelRow, error)
	// DisableChannel 把渠道置为手动禁用（status=2），走 POST /api/channel/:id/status。
	DisableChannel(ctx context.Context, channelID int) error
	// EnableChannel 把渠道恢复为启用（status=1），走 POST /api/channel/:id/status。
	EnableChannel(ctx context.Context, channelID int) error
	// DeleteLogs 删除 targetSec 之前的历史日志，走 DELETE /api/log/?target_timestamp=。
	// 返回实际删除行数。
	DeleteLogs(ctx context.Context, targetSec int64) (int64, error)
	// ErrorLogList 走 GET /api/log/?type=5 拉最近错误日志（type=5=LogTypeError）。
	// channelID=0 不按渠道过滤；startSec 为秒级下限（created_at >=）；limit 为返回上限。
	// 分页自动抹平，按 created_at DESC 返回（与官方一致）。
	ErrorLogList(ctx context.Context, channelID int, startSec int64, limit int) ([]LogRow, error)
	// LogList 走 GET /api/log/ 拉分页日志（全类型全字段过滤）。
	// page 从 1 起，pageSize 单页条数。返回该页日志行 + total 总数。全程官方 REST。
	LogList(ctx context.Context, f LogFilter, page, pageSize int) ([]LogRow, int64, error)
	// LogStat 走 GET /api/log/stat 拉聚合统计（额度/耗时/首字/RPM/TPM/错误码分布）。
	// 复用 LogFilter 过滤条件（stat 端点忽略分页字段）。全程官方 REST。
	LogStat(ctx context.Context, f LogFilter) (LogStatData, error)
	// LogBatchInsert 走 POST /api/log/batch 把归档日志写入该站（需 root SK）。
	// 主站按 (site, request_id) 幂等去重，返回实际写入与跳过条数；
	// 同步侧用重叠窗口重复投递保证不漏，故 skipped > 0 属正常态。
	// 单次条数不得超过 LogBatchMaxSize，超限主站整批拒绝。
	LogBatchInsert(ctx context.Context, rows []LogRow) (inserted int, skipped int, err error)
	// CurrencyConfig 走 GET /api/status（公开端点）拉计费展示配置：
	// quota_per_unit（多少 quota = 1 美元）与 usd_exchange_rate（1 美元兑本币）。
	// 供前端把额度 quota 换算成人民币展示。
	CurrencyConfig(ctx context.Context) (CurrencyConfig, error)
	// TokenList 走 GET /api/token/all 拉分页令牌（管理员全站视图，key 已脱敏）。
	// page 从 1 起。返回该页行 + total 总数。全程官方 REST。
	TokenList(ctx context.Context, page, pageSize int) ([]TokenRow, int64, error)
	// TokenSearch 走 GET /api/token/all/search 多维搜索令牌（key 已脱敏）。
	// 复用分页语义（page 从 1 起），返回该页行 + total。
	TokenSearch(ctx context.Context, f TokenFilter, page, pageSize int) ([]TokenRow, int64, error)
	// TokenGetByID 按 ID 精确读取单个令牌（管理员全站视图，key 已脱敏）。
	// 内部走 TokenSearch 翻页定位并精确匹配 ID；未命中返回 UpstreamError{Code:"not_found"}。
	TokenGetByID(ctx context.Context, id int64) (TokenRow, error)
	// UserList 走 GET /api/user/ 拉分页用户（管理员全站视图，password/access_token 主站已 Omit）。
	// page 从 1 起。返回该页行 + total 总数。全程官方 REST。
	UserList(ctx context.Context, page, pageSize int) ([]UserRow, int64, error)
	// UserSearch 走 GET /api/user/search 多维搜索用户。
	// 复用分页语义（page 从 1 起），返回该页行 + total。
	UserSearch(ctx context.Context, f UserFilter, page, pageSize int) ([]UserRow, int64, error)

	// GetSqlExecStatus 读主站 SQL 执行能力当前配置，走 GET /api/option/（需 root）。
	// 返回总开关是否开启，以及全局 IP 白名单是否为空（白名单空时即使总开关开也不可用）。
	GetSqlExecStatus(ctx context.Context) (SqlExecStatus, error)
	// SetSqlExecEnabled 开/关主站 SQL 执行总开关 SqlExecEnabled，走 PUT /api/option/（需 root）。
	// 仅控制总开关，不触碰 IP 白名单。
	SetSqlExecEnabled(ctx context.Context, enabled bool) error
	// SetSqlExecWhitelist 设置全局 IP 白名单 SqlExecGlobalAllowedIPs，走 PUT /api/option/（需 root）。
	// csv 为逗号分隔的 CIDR/裸 IP 列表（空字符串即清空白名单）。
	SetSqlExecWhitelist(ctx context.Context, csv string) error

	// --- SQLExec / SQLQuery（仅用于官方 REST 无法覆盖的场景） ---

	// SQLExec 执行模板化 SQL：POST {base_url}/api/sql/exec body {name, params}。
	// 仅用于聚合统计、多维排行、趋势序列、quota 清理等
	// 官方 REST API 无对应端点的场景。
	SQLExec(ctx context.Context, name string, params map[string]any) (SQLResult, error)
	// SQLQuery 执行只读裸 SQL（POST {base_url}/api/sql/query body {sql, max_rows}）。
	// 受 SqlQueryPassthroughEnabled 开关约束，prod 默认关。
	SQLQuery(ctx context.Context, sql string, maxRows int) (SQLResult, error)
}

// SqlExecStatus 是主站 SQL 执行能力的当前配置快照（来自 GET /api/option/）。
type SqlExecStatus struct {
	Enabled        bool   // 总开关 SqlExecEnabled
	WhitelistEmpty bool   // 全局 IP 白名单 SqlExecGlobalAllowedIPs 是否为空
	Whitelist      string // 全局 IP 白名单原始值（逗号分隔 CIDR/裸 IP），供编辑回显
}

// SQLResult 是模板 SQL 的列+行结果。
type SQLResult struct {
	Columns  []string
	Rows     [][]any
	RowCount int `json:"row_count"`
}

// ChannelRow 是渠道列表的一行（对应官方 GET /api/channel/ 返回的渠道对象子集）。
type ChannelRow struct {
	ID       int
	Name     string
	Type     int
	Status   int
	BaseURL  string
	Models   string
	Priority int64
	Group    string // 所属分组，主站为逗号分隔的多值（如 "default,vip"）
}

// LogRow 是日志的一行（对应官方 GET /api/log/ 返回的 Log 对象子集）。
// Other 承载 JSON 文本，可解析出倍率、管理员信息、frt 等（DB 端零 JSON 函数）。
type LogRow struct {
	ID                int64
	Type              int // 官方 log type：1充值/2消费/3管理/4系统/5错误
	CreatedAt         int64
	ChannelID         int64
	ChannelName       string
	Username          string
	TokenName         string
	TokenID           int64
	ModelName         string
	Quota             int64
	PromptTokens      int64
	CompletionTokens  int64
	UseTime           int64 // 秒
	IsStream          bool
	Group             string
	IP                string
	RequestID         string
	UpstreamRequestID string
	Content           string
	Other             string
	// UserID 是日志所属用户在该站的 id。日志同步时原值透传到目标站
	// （源站用户由目标站复制而来，同号即同人）。
	UserID int64
	// Site 是日志的来源站标识（对应主站 SITE_NAME）。本站自产日志该值为空，
	// 归档写入时同步侧会用源站 id 兜底填充，保证幂等键始终有 site 分量。
	Site string
	// IDIsDisplayOnly 为 true 表示 ID 是按页重排的展示序号而非真实主键
	// （日志库为 ClickHouse 时如此）。跨站同步据此判断能否把 ID 作为
	// source_id 投递：为 true 时不投递，否则跨页序号碰撞会让目标站误吞日志。
	IDIsDisplayOnly bool
}

// LogStatData 是官方 GET /api/log/stat 返回的统计聚合（透传字段，前端直接消费）。
type LogStatData struct {
	Quota        float64          `json:"quota"`
	Rpm          float64          `json:"rpm"`
	Tpm          float64          `json:"tpm"`
	UseTimeAvg   float64          `json:"use_time_avg"`
	UseTimeMin   float64          `json:"use_time_min"`
	UseTimeMax   float64          `json:"use_time_max"`
	UseTimeP50   float64          `json:"use_time_p50"`
	UseTimeP95   float64          `json:"use_time_p95"`
	UseTimeP99   float64          `json:"use_time_p99"`
	FrtAvg       float64          `json:"frt_avg"`
	FrtMin       float64          `json:"frt_min"`
	FrtMax       float64          `json:"frt_max"`
	FrtP50       float64          `json:"frt_p50"`
	FrtP95       float64          `json:"frt_p95"`
	FrtP99       float64          `json:"frt_p99"`
	Total        int64            `json:"total"`
	SuccessCount int64            `json:"success_count"`
	FailedCount  int64            `json:"failed_count"`
	UnknownCount int64            `json:"unknown_count"`
	ErrorCodes   []LogStatErrCode `json:"error_codes"`
}

// CurrencyConfig 是从主站 GET /api/status 提取的计费展示配置子集，字段与含义
// 完全对应主站前端 web/default/src/lib/currency.ts 的 getCurrencyDisplay：
// 运管端按同一套规则把 quota 渲染成用户在业务站看到的金额，不自创口径。
//
//	显示值 = quota / QuotaPerUnit * 汇率
//	符号与汇率由 QuotaDisplayType 决定：
//	  USD    → 汇率 1，符号 $
//	  CNY    → 汇率 USDExchangeRate，符号 ¥
//	  TOKENS → 不换算，直接显示 quota 整数（符号空）
//	  CUSTOM → 汇率 CustomCurrencyExchangeRate，符号 CustomCurrencySymbol
type CurrencyConfig struct {
	QuotaPerUnit               float64 `json:"quota_per_unit"`
	QuotaDisplayType           string  `json:"quota_display_type"` // USD|CNY|TOKENS|CUSTOM，缺省按 USD
	USDExchangeRate            float64 `json:"usd_exchange_rate"`
	CustomCurrencySymbol       string  `json:"custom_currency_symbol"`
	CustomCurrencyExchangeRate float64 `json:"custom_currency_exchange_rate"`
}

// 主站 quota_display_type 取值，与 setting/operation_setting/general_setting.go 对齐。
const (
	QuotaDisplayUSD    = "USD"
	QuotaDisplayCNY    = "CNY"
	QuotaDisplayTokens = "TOKENS"
	QuotaDisplayCustom = "CUSTOM"
)

// defaultQuotaPerUnit 是主站 QuotaPerUnit 缺省值（500000 quota = 1 美元）。
const defaultQuotaPerUnit = 500000.0

// DisplayScale 返回把 quota 换算成显示金额的除数与符号：显示值 = quota / scale * 1，
// 其中 scale = QuotaPerUnit / 汇率。TOKENS 模式不换算，返回 scale=1、符号空。
// 该方法是运管端唯一的换算入口，poll job 与 handler 都经它渲染，保证与业务站一致。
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

// QuotaToDisplay 把 quota 原始整数换算成显示金额（浮点）。TOKENS 模式原样返回。
func (c CurrencyConfig) QuotaToDisplay(quota int64) float64 {
	scale, _, isTokens := c.DisplayScale()
	if isTokens {
		return float64(quota)
	}
	return float64(quota) / scale
}

// DisplayToQuota 把用户按显示货币填写的阈值换算回 quota 整数，供判定与存储。
// TOKENS 模式原样返回。四舍五入到整数，避免浮点误差累积成 off-by-one。
func (c CurrencyConfig) DisplayToQuota(amount float64) int64 {
	scale, _, isTokens := c.DisplayScale()
	if isTokens {
		return int64(amount)
	}
	return int64(amount*scale + 0.5)
}

// LogStatErrCode 是错误码分布的一项。Code 是 HTTP 状态码，主站以数字返回
// （如 500、400），故用 int；前端仅作展示，数字可直接渲染。
type LogStatErrCode struct {
	Code  int   `json:"code"`
	Count int64 `json:"count"`
}

// LogFilter 承载官方 GET /api/log/ 的过滤条件。
// 零值语义：Type=0 全部类型；字符串空不过滤；时间戳 0 不设边界；ChannelID=0 不按渠道过滤。
type LogFilter struct {
	Type              int   // 0全部 1充值 2消费 3管理 4系统 5错误
	StartSec          int64 // start_timestamp（秒）
	EndSec            int64 // end_timestamp（秒）
	Username          string
	TokenName         string
	ModelName         string
	ChannelID         int
	Group             string
	RequestID         string
	UpstreamRequestID string
	StreamStatus      string
}

// TokenRow 是令牌的一行（对应主站 GET /api/token/all 返回的 Token 对象子集，key 已脱敏）。
type TokenRow struct {
	ID                  int64
	Name                string
	Key                 string // 主站已脱敏（前4+**********+后4）
	Status              int    // 1启用 2禁用 3过期 4耗尽
	Username            string
	Group               string
	RemainQuota         int64
	UsedQuota           int64
	UnlimitedQuota      bool
	ExpiredTime         int64 // -1 永不过期
	CreatedTime         int64
	AccessedTime        int64
	RPMLimit            int64
	ModelLimitsEnabled  bool
	ModelLimits         string
	AllowIps            string // 主站 *string，nil 归一化为空
	Remark              string
	DeptName            string
	Groups              string // 有序可用分组 JSON 数组（主站 groups 字段）
	SmartRouteEnabled   bool   // 智能路由开关
	CrossGroupRetry     bool   // 跨分组重试（auto 分组）
	ChannelRouteEnabled bool   // 渠道路由开关
	ChannelRouteID      int64  // 渠道路由 ID
	DeptID              int64  // 部门 ID
}

// TokenFilter 承载官方 GET /api/token/all/search 的过滤条件。
// 零值语义：字符串空不过滤；Status=0 不过滤。
type TokenFilter struct {
	Keyword  string // 关键词（令牌名，主站 keyword 参数）
	Token    string // 密钥（主站 token 参数，前缀/精确）
	Username string
	Group    string
	Status   int // 0 不过滤；1启用 2禁用 3过期 4耗尽
}

// UserRow 是用户的一行（对应主站 GET /api/user/ 返回的 User 对象子集）。
// 注意：主站 User 模型没有「过期时间」字段，只有 Status（1启用 2禁用）与 LastLoginAt，
// 故用户侧不提供 ExpiredTime；过期语义仅存在于令牌（TokenRow.ExpiredTime）。
type UserRow struct {
	ID           int64
	Username     string
	DisplayName  string
	Role         int // 1普通 10管理员 100超管
	Status       int // 1启用 2禁用
	Email        string
	Group        string
	Quota        int64 // 剩余额度（主站内部单位）
	UsedQuota    int64
	RequestCount int64
	Remark       string
	CreatedAt    int64
	LastLoginAt  int64 // 0 表示从未登录
}

// UserFilter 承载官方 GET /api/user/search 的过滤条件。
// 零值语义：字符串空不过滤；Role/Status=0 不过滤（主站按参数是否存在判断，0 视为不传）。
type UserFilter struct {
	Keyword string // 关键词（用户名/显示名/邮箱，主站 keyword 参数）
	Group   string
	Role    int // 0 不过滤；1普通 10管理员 100超管
	Status  int // 0 不过滤；1启用 2禁用
}


// TokenQuotaAPI is the optional station capability for atomic token balance
// adjustments. Both the private main and the synchronized upstream expose
// POST /api/token/all/:id/quota. Never fall back to the token editing API.
type TokenQuotaAPI interface {
	AdjustTokenQuota(ctx context.Context, tokenID, delta int64) (TokenQuotaResult, error)
}

// TokenQuotaResult contains the source's confirmed adjustment and observed
// before/after balances. Concurrent consumption can change the snapshots.
type TokenQuotaResult struct {
	Before int64
	After  int64
	Delta  int64
}
