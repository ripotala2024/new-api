package dashboard

import "time"

// nowSecDefault 返回当前秒级 unix（未注入 now 时默认）。
func nowSecDefault() int64 { return time.Now().Unix() }

// 类型转换辅助（SQLResult.Rows 是 []any，driver 可能返回 int64/float64/[]byte/string）。

func toInt(v any) int { return int(toInt64(v)) }

func toInt64(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	case []byte:
		return parseInt64([]byte(n))
	case string:
		return parseInt64([]byte(n))
	default:
		return 0
	}
}

func toStr(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case []byte:
		return string(s)
	default:
		return ""
	}
}

func parseInt64(b []byte) int64 {
	var n int64
	neg := false
	for i, c := range b {
		if i == 0 && c == '-' {
			neg = true
			continue
		}
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int64(c-'0')
	}
	if neg {
		return -n
	}
	return n
}
