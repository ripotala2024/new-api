package chquality

const (
	sourceLocal  = "local"
	sourceRemote = "remote"
)

// chooseSource 决定数据源：区间 [from,to) 完全落在本地保留期内 → local；否则（超期/跨界）→ remote。
func chooseSource(from, to, now, dailyRetainSec int64) string {
	if from >= now-dailyRetainSec {
		return sourceLocal
	}
	return sourceRemote
}

// errorRate 计算错误率 errors/(calls+errors)；分母为 0 返回 0。
func errorRate(errors, calls int64) float64 {
	denom := calls + errors
	if denom <= 0 {
		return 0
	}
	return float64(errors) / float64(denom)
}

// parseRange 把 range 关键字 / 自定义 from,to 解析为秒级 [from,to)。
// today=当天0点→now；7d/30d=now-N天→now；custom 用传入 from,to。
func parseRange(key string, customFrom, customTo, now int64) (int64, int64) {
	switch key {
	case "custom":
		if customFrom > 0 && customTo > customFrom {
			return customFrom, customTo
		}
		fallthrough
	case "today":
		return now - (now % 86400), now
	case "7d":
		return now - 7*86400, now
	case "30d":
		return now - 30*86400, now
	default:
		return now - (now % 86400), now
	}
}
