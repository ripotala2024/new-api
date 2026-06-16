package channel

// ChannelView 是渠道页列表行的展示 DTO。
type ChannelView struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Type       int    `json:"type"`
	TypeName   string `json:"type_name"`  // 渠道类型可读名（前端配色用）
	Status     string `json:"status"`     // enabled / manually_disabled / auto_disabled
	StatusRaw  int    `json:"status_raw"` // 1 / 2 / 3
	BaseURL    string `json:"base_url"`
	Models     string `json:"models"`
	Priority   int64  `json:"priority"`    // 渠道优先级（数值越大越优先）
	ErrorCount int64  `json:"error_count"` // 当前时间窗内错误日志数
}

// channelTypeNames 是主站 channel.type 枚举到可读名的映射。
// ops-site 是独立 module，不 import 主仓 constant，本地维护常用映射，缺失走 Unknown。
var channelTypeNames = map[int]string{
	1: "OpenAI", 2: "Midjourney", 3: "Azure", 4: "Ollama", 6: "OpenAIMax",
	7: "OhMyGPT", 8: "Custom", 14: "Anthropic", 15: "Baidu", 16: "Zhipu",
	17: "Ali", 18: "Xunfei", 20: "OpenRouter", 23: "Tencent", 24: "Gemini",
	25: "Moonshot", 27: "Perplexity", 33: "AWS", 34: "Cohere", 35: "MiniMax",
	40: "SiliconFlow", 41: "VertexAI", 42: "Mistral", 43: "DeepSeek",
	45: "VolcEngine", 48: "Xai", 57: "Codex",
}

// typeName 返回 channel type 的可读名，未知返回 "Unknown"。
func typeName(t int) string {
	if n, ok := channelTypeNames[t]; ok {
		return n
	}
	return "Unknown"
}

// statusLabel 把主站 channel.status 枚举映射为可读标签。
// 主站枚举：1=enabled, 2=manually_disabled, 3=auto_disabled。
func statusLabel(s int) string {
	switch s {
	case 1:
		return "enabled"
	case 2:
		return "manually_disabled"
	case 3:
		return "auto_disabled"
	default:
		return "unknown"
	}
}

// windowSeconds 是错误数时间窗下拉选项（秒）。UI：1h/3h/12h/24h。
var windowSeconds = map[string]int64{
	"1h": 3600, "3h": 10800, "12h": 43200, "24h": 86400,
}
