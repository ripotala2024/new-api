package logdegrade

import "time"

// nowSecDefault 返回当前秒级 unix（job/handler 未注入 now 时的默认实现）。
func nowSecDefault() int64 { return time.Now().Unix() }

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
