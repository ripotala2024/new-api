package datasource

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestGuessIcon(t *testing.T) {
	cases := []struct {
		name string
		site string
		url  string
		want string
	}{
		{"地域-北京", "中国主站", "http://x", "🇨🇳"},
		{"地域-国际英文", "Intl Site", "http://us.example.com", "🌎"},
		{"地域-东京", "原东京号池", "https://kiro.tokyo.example.com", "🇯🇵"},
		{"地域-新加坡", "新加坡号池", "http://x/dashboard", "🇸🇬"},
		{"业务-号池优先于无地域", "某号池", "http://x", "🏊"},
		{"业务-CCH", "中国CCH", "http://x:30023", "🇨🇳"}, // 地域「中国」先命中，验证优先级
		{"业务-claude", "claude relay", "http://x", "🤖"},
		{"预下线", "旧节点<预下线>", "http://x", "📦"},
		{"兜底-中文首字", "杭州节点", "http://x", "杭"},
		{"兜底-英文首字母大写", "grafana", "https://g.com", "G"},
		{"全空兜底", "", "", "•"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, guessIcon(c.site, c.url))
		})
	}
}
