package chquality

// ChannelRate 是排行表一行：渠道 + 区间错误率 + 计数。
type ChannelRate struct {
	ChannelID int64   `json:"channel_id"`
	Calls     int64   `json:"calls"`
	Errors    int64   `json:"errors"`
	ErrorRate float64 `json:"error_rate"`
}

type rankResp struct {
	Source string        `json:"source"` // local | remote
	Rows   []ChannelRate `json:"rows"`
}

type kpiResp struct {
	Source       string  `json:"source"`
	AvgErrorRate float64 `json:"avg_error_rate"`
	HighRisk     int     `json:"high_risk"` // 错误率 ≥ 阈值的渠道数
	Healthy      int     `json:"healthy"`   // 错误率 < 健康阈值的渠道数
}

// ChannelEvent 是 logdegrade degrade_event 的一行（钻取展示）。
type ChannelEvent struct {
	RuleName    string `json:"rule_name"`
	Action      string `json:"action"`
	Threshold   int64  `json:"threshold"`
	ActualValue int64  `json:"actual_value"`
	CreatedAt   int64  `json:"created_at"`
}

// TrendPoint 是某渠道按天错误率序列的一个点。
type TrendPoint struct {
	Day       int64   `json:"day"`
	Calls     int64   `json:"calls"`
	Errors    int64   `json:"errors"`
	ErrorRate float64 `json:"error_rate"`
}
