package balance

import "time"

// nowSec 返回当前秒级 unix（本地系统时区无关，时间戳本身是 UTC 秒）。
func nowSec() int64 { return time.Now().Unix() }

// dayString 把秒级 unix 转本地时区 YYYY-MM-DD。
func dayString(sec int64) string {
	return time.Unix(sec, 0).Format("2006-01-02")
}

// dayStartSec 返回 sec 所在本地自然日 00:00 的秒级 unix。
func dayStartSec(sec int64) int64 {
	t := time.Unix(sec, 0)
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location()).Unix()
}
