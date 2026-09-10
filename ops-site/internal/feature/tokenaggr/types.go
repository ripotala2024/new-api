package tokenaggr

// 分页常量。
const (
	defaultPageSize = 20
	maxPageSize     = 100
)

// tokenStatusNames 主站 token status → 可读名。
var tokenStatusNames = map[int]string{
	1: "启用", 2: "禁用", 3: "已过期", 4: "已耗尽",
}

func tokenStatusName(s int) string {
	if n, ok := tokenStatusNames[s]; ok {
		return n
	}
	return "未知"
}

// TokenView 是令牌归集表格行的展示 DTO。表格用精简字段预览，
// 详情滑窗消费全量字段。
type TokenView struct {
	ID                 int64  `json:"id"`
	Name               string `json:"name"`
	Key                string `json:"key"` // 主站已脱敏
	Status             int    `json:"status"`
	StatusName         string `json:"status_name"`
	Username           string `json:"username"`
	Group              string `json:"group"`
	RemainQuota        int64  `json:"remain_quota"`
	UsedQuota          int64  `json:"used_quota"`
	UnlimitedQuota     bool   `json:"unlimited_quota"`
	ExpiredTime        int64  `json:"expired_time"`
	CreatedTime        int64  `json:"created_time"`
	AccessedTime       int64  `json:"accessed_time"`
	RPMLimit           int64  `json:"rpm_limit"`
	ModelLimitsEnabled bool   `json:"model_limits_enabled"`
	ModelLimits        string `json:"model_limits"`
	AllowIps           string `json:"allow_ips"`
	Remark             string `json:"remark"`
	DeptName           string `json:"dept_name"`
}

// QueryResult 是 /api/query 的响应体。
type QueryResult struct {
	Items    []TokenView `json:"items"`
	Total    int64       `json:"total"`
	Page     int         `json:"page"`
	PageSize int         `json:"page_size"`
}

// QuotaDeltaReq 是 POST /api/quota-delta 的请求体。
type QuotaDeltaReq struct {
	TokenID     int64   `json:"token_id"`
	DeltaAmount float64 `json:"delta_amount"` // 金额（人民币/美元/自定义货币，视主站配置）
	Direction   string  `json:"direction"`    // "increase" 或 "decrease"
}

// QuotaDeltaResp 是 POST /api/quota-delta 的响应体。
type QuotaDeltaResp struct {
	TokenID     int64  `json:"token_id"`
	TokenName   string `json:"token_name"`
	BeforeQuota int64  `json:"before_quota"` // 调整前 quota
	AfterQuota  int64  `json:"after_quota"`  // 调整后 quota
	DeltaQuota  int64  `json:"delta_quota"`  // 实际变化的 quota（带符号）
	Currency    string `json:"currency"`     // 货币符号（¥/$等，供前端展示）
}
