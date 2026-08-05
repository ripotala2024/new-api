package upstream

import "testing"

func TestLogRowCacheTokens(t *testing.T) {
	cases := []struct {
		name  string
		other string
		want  int64
	}{
		{
			// 主站数值经 JSON 往返一定是 float64，若按 int64 断言会永远取到 0。
			name:  "正常解析",
			other: `{"cache_tokens":1024,"model_ratio":6.9}`,
			want:  1024,
		},
		{
			name:  "浮点数取整",
			other: `{"cache_tokens":1024.0}`,
			want:  1024,
		},
		{name: "无该键", other: `{"model_ratio":6.9}`, want: 0},
		{name: "空字符串", other: ``, want: 0},
		{name: "非法 JSON", other: `{broken`, want: 0},
		{name: "类型不符", other: `{"cache_tokens":"1024"}`, want: 0},
		{name: "值为 null", other: `{"cache_tokens":null}`, want: 0},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := LogRow{Other: c.other}.CacheTokens()
			if got != c.want {
				t.Errorf("CacheTokens() = %d，want %d", got, c.want)
			}
		})
	}
}
