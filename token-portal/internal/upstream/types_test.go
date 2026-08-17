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

func TestLogRowCacheCreationTokens(t *testing.T) {
	cases := []struct {
		name  string
		other string
		want  int64
	}{
		{
			name:  "正常解析",
			other: `{"cache_creation_tokens":2048,"cache_tokens":1024}`,
			want:  2048,
		},
		{
			name:  "浮点数取整",
			other: `{"cache_creation_tokens":2048.0}`,
			want:  2048,
		},
		{
			// 只有缓存读时写入量为 0，两个键互不影响
			name:  "仅有缓存读",
			other: `{"cache_tokens":1024}`,
			want:  0,
		},
		{
			// 5m/1h 分档不参与总量回退，缺总量键就是 0
			name:  "仅有分档不取总量",
			other: `{"cache_creation_tokens_5m":512,"cache_creation_tokens_1h":256}`,
			want:  0,
		},
		{name: "空字符串", other: ``, want: 0},
		{name: "非法 JSON", other: `{broken`, want: 0},
		{name: "类型不符", other: `{"cache_creation_tokens":"2048"}`, want: 0},
		{name: "值为 null", other: `{"cache_creation_tokens":null}`, want: 0},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := LogRow{Other: c.other}.CacheCreationTokens()
			if got != c.want {
				t.Errorf("CacheCreationTokens() = %d，want %d", got, c.want)
			}
		})
	}
}

func TestLogRowFrtMs(t *testing.T) {
	cases := []struct {
		name     string
		isStream bool
		other    string
		want     int64
	}{
		// 主站 frt 单位毫秒，经 JSON 为 float64
		{name: "流式有 frt", isStream: true, other: `{"frt":10430,"cache_tokens":1}`, want: 10430},
		{name: "流式浮点 frt", isStream: true, other: `{"frt":880.0}`, want: 880},
		{name: "非流忽略 frt", isStream: false, other: `{"frt":10430}`, want: 0},
		{name: "流式无 frt", isStream: true, other: `{"cache_tokens":1}`, want: 0},
		{name: "流式空 other", isStream: true, other: ``, want: 0},
		{name: "流式 frt 为 0", isStream: true, other: `{"frt":0}`, want: 0},
		{name: "流式非法 JSON", isStream: true, other: `{broken`, want: 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := LogRow{IsStream: c.isStream, Other: c.other}.FrtMs()
			if got != c.want {
				t.Errorf("FrtMs() = %d，want %d", got, c.want)
			}
		})
	}
}

// TestRateLimitedClassification 锁住 429 的归类。
//
// 主站对令牌搜索与日志接口都设了频次限制。限流必须与通用 http 错误区分：
// 前者可重试且应保留用户已看到的数据，后者是故障。若归错类，前端只能
// 按故障处理，把有效数据一起否掉。
func TestRateLimitedClassification(t *testing.T) {
	for _, c := range []struct {
		code string
		want bool
	}{
		{CodeRateLimited, true},
		{"http", false},
		{"network", false},
		{"decode", false},
		{"upstream_error", false},
	} {
		e := &Error{Station: "s0", Code: c.code, Msg: "x"}
		if got := e.RateLimited(); got != c.want {
			t.Errorf("Code=%q RateLimited() = %v，want %v", c.code, got, c.want)
		}
	}
}
