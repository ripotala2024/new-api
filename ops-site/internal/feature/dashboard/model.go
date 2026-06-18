package dashboard

import "encoding/json"

// channel status 原始值（与主站 channels.status 对齐）。
const (
	statusEnabled        = 1
	statusManualDisabled = 2
	statusAutoDisabled   = 3
)

// ChannelError 是单渠道在时间窗内的错误计数明细。
type ChannelError struct {
	ChannelID int    `json:"channel_id"`
	Name      string `json:"name"`
	Errors    int64  `json:"errors"`
}

// HealthSnapshot 是一次聚合的渠道健康快照。
type HealthSnapshot struct {
	ID               int64          `json:"id"`
	TS               int64          `json:"ts"`
	Total            int            `json:"total"`
	Enabled          int            `json:"enabled"`
	ManuallyDisabled int            `json:"manually_disabled"`
	AutoDisabled     int            `json:"auto_disabled"`
	WindowSec        int            `json:"window_sec"`
	TotalErrors      int64          `json:"total_errors"`
	TopErrors        []ChannelError `json:"top_errors"` // detail_json 反序列化
}

// ChannelCount 是单渠道在某时间窗的调用与错误计数（渠道质量中心采集用）。
type ChannelCount struct {
	ChannelID int64 `json:"channel_id"`
	Calls     int64 `json:"calls"`
	Errors    int64 `json:"errors"`
}

// ChannelDailyRow 是 channel_daily 表一行（按天的渠道计数）。
type ChannelDailyRow struct {
	Day       int64 `json:"day"`
	ChannelID int64 `json:"channel_id"`
	Calls     int64 `json:"calls"`
	Errors    int64 `json:"errors"`
}

// Channel5minRow 是 channel_snapshot_5min 表一行。
type Channel5minRow struct {
	TS        int64 `json:"ts"`
	ChannelID int64 `json:"channel_id"`
	Calls     int64 `json:"calls"`
	Errors    int64 `json:"errors"`
}

// marshalDetail 把渠道级错误明细序列化为 detail_json（D2: otherjson）。
func marshalDetail(top []ChannelError) string {
	if len(top) == 0 {
		return "[]"
	}
	b, err := json.Marshal(top)
	if err != nil {
		return "[]"
	}
	return string(b)
}

// unmarshalDetail 把 detail_json 反序列化回明细（容错：解析失败返回空切片）。
func unmarshalDetail(s string) []ChannelError {
	if s == "" {
		return nil
	}
	var out []ChannelError
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil
	}
	return out
}
