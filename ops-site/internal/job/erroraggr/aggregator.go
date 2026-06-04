package erroraggr

import (
	"time"
)

// AggregatedError 聚合后的错误统计
type AggregatedError struct {
	ChannelID    int64
	ErrorCode    string
	WindowStart  time.Time
	Count        int
	LatestSample string
	Source       string
}

// AlignToWindow 将时间对齐到指定分钟数的时间窗起点
// 例如：windowMinutes=5 时，10:03:47 -> 10:00:00, 10:07:12 -> 10:05:00
func AlignToWindow(t time.Time, windowMinutes int) time.Time {
	return t.Truncate(time.Duration(windowMinutes) * time.Minute)
}

// Aggregate 对原始错误按时间窗、渠道、错误码、来源进行分组聚合
func Aggregate(rawErrors []RawError, windowMinutes int) []AggregatedError {
	if len(rawErrors) == 0 {
		return []AggregatedError{}
	}

	// 使用 map 按 (channel_id, error_code, window_start, source) 四元组分组
	type groupKey struct {
		channelID   int64
		errorCode   string
		windowStart time.Time
		source      string
	}

	groups := make(map[groupKey]*AggregatedError)

	for _, raw := range rawErrors {
		windowStart := AlignToWindow(raw.Timestamp, windowMinutes)
		key := groupKey{
			channelID:   raw.ChannelID,
			errorCode:   raw.ErrorCode,
			windowStart: windowStart,
			source:      raw.Source,
		}

		if agg, exists := groups[key]; exists {
			// 累加计数
			agg.Count++
			// 更新为最新的 sample（假设 rawErrors 按时间排序，或者比较时间戳）
			if raw.Timestamp.After(groups[key].WindowStart) || agg.LatestSample == "" {
				agg.LatestSample = raw.Sample
			}
		} else {
			// 创建新分组
			groups[key] = &AggregatedError{
				ChannelID:    raw.ChannelID,
				ErrorCode:    raw.ErrorCode,
				WindowStart:  windowStart,
				Count:        1,
				LatestSample: raw.Sample,
				Source:       raw.Source,
			}
		}
	}

	// 转换 map 为 slice
	result := make([]AggregatedError, 0, len(groups))
	for _, agg := range groups {
		result = append(result, *agg)
	}

	return result
}
