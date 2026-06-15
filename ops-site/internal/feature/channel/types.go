package channel

// ChannelView 是渠道页列表行的展示 DTO。
type ChannelView struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Type       int    `json:"type"`
	Status     string `json:"status"`     // enabled / manually_disabled / auto_disabled
	StatusRaw  int    `json:"status_raw"` // 1 / 2 / 3
	BaseURL    string `json:"base_url"`
	Models     string `json:"models"`
	ErrorCount int64  `json:"error_count"` // 当前时间窗内错误日志数
}

// statusLabel 把主站 channel.status 枚举映射为可读标签。
// 主站枚举：1=enabled, 2=manually_disabled, 3=auto_disabled。
func statusLabel(s int) string {
	switch s {
	case 1:
		return "enabled"
	case 2:
		return "manually_disabled"
	case 3:
		return "auto_disabled"
	default:
		return "unknown"
	}
}

// windowSeconds 是错误数时间窗下拉选项（秒）。UI：1h/3h/12h/24h。
var windowSeconds = map[string]int64{
	"1h": 3600, "3h": 10800, "12h": 43200, "24h": 86400,
}
