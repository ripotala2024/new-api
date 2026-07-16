package datasource

import "strings"

// iconRule 是一条图标关键词映射：任一 kw（已小写）出现在 name+url 中即命中 icon。
// 顺序即优先级：地域先于业务类型。前端 shell-nav.js 的 LINKED_ICON_RULES 必须与此保持一致。
type iconRule struct {
	kw   []string
	icon string
}

var iconRules = []iconRule{
	// 地域
	{[]string{"北京", "中国", "cn"}, "🇨🇳"},
	{[]string{"国际", "美", "us", "弗吉尼亚"}, "🌎"},
	{[]string{"东京", "日本", "jp", "tokyo"}, "🇯🇵"},
	{[]string{"新加坡", "sg"}, "🇸🇬"},
	// 业务类型
	{[]string{"号池", "pool"}, "🏊"},
	{[]string{"预下线", "下线", "deprecated"}, "📦"},
	{[]string{"cch", "claude"}, "🤖"},
	{[]string{"主站", "main"}, "🏠"},
	{[]string{"业务站", "api"}, "🚀"},
}

// guessIcon 按关键词启发映射为站点挑一个 emoji；全不命中则取名称首个字符（大写化），
// 空名返回 "•"。仅供 icon 为空时调用，绝不覆盖已有 icon。
func guessIcon(name, url string) string {
	hay := strings.ToLower(name + " " + url)
	for _, r := range iconRules {
		for _, kw := range r.kw {
			if strings.Contains(hay, kw) {
				return r.icon
			}
		}
	}
	for _, ch := range strings.TrimSpace(name) {
		return strings.ToUpper(string(ch)) // 首个 rune（中文首字 / 英文首字母大写）
	}
	return "•"
}
