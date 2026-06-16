package logdegrade

import (
	"strconv"
	"time"
)

// nowSecDefault 返回当前秒级 unix（job/handler 未注入 now 时的默认实现）。
func nowSecDefault() int64 { return time.Now().Unix() }

// columnIndex 把列名映射到列下标，便于按名取值（不依赖列顺序）。
func columnIndex(cols []string) map[string]int {
	m := make(map[string]int, len(cols))
	for i, c := range cols {
		m[c] = i
	}
	return m
}

// at 安全取 row 的第 i 个元素；i<0 或越界返回 nil。
func at(row []any, i int) any {
	if i < 0 || i >= len(row) {
		return nil
	}
	return row[i]
}

// distinctChannels 返回待评估的渠道集合。
// 规则绑定具体 channelID(!=0) 时只评估该渠道；channelID=0(全部)时取日志中出现的所有渠道。
func distinctChannels(logs []ErrorLog, ruleChannelID int64) []int64 {
	if ruleChannelID != 0 {
		return []int64{ruleChannelID}
	}
	seen := map[int64]bool{}
	var out []int64
	for _, l := range logs {
		if !seen[l.ChannelID] {
			seen[l.ChannelID] = true
			out = append(out, l.ChannelID)
		}
	}
	return out
}

func toInt64(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	case []byte:
		i, _ := strconv.ParseInt(string(n), 10, 64)
		return i
	case string:
		i, _ := strconv.ParseInt(n, 10, 64)
		return i
	}
	return 0
}

func toStr(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case []byte:
		return string(s)
	}
	return ""
}
