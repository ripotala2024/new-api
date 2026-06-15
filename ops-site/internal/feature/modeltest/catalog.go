package modeltest

import "strings"

// Category 模型分类。
type Category struct {
	Key    string   `json:"key"` // gpt/claude/gemini/img
	Label  string   `json:"label"`
	Models []string `json:"models"`
	IsImg  bool     `json:"is_img"`
}

// builtinCatalog 内置模型名单，随官方更新集中维护（spec §7.7）。
func builtinCatalog() []Category {
	return []Category{
		{Key: "gpt", Label: "GPT 系", Models: []string{"gpt-5.5", "gpt-5.4"}},
		{Key: "claude", Label: "Claude 系", Models: []string{"claude-opus-4-8", "claude-sonnet-4-6"}},
		{Key: "gemini", Label: "Gemini 系", Models: []string{"gemini-3.1-pro", "gemini-3.0-flash"}},
		{Key: "img", Label: "画图", Models: []string{"gpt-image-2"}, IsImg: true},
	}
}

// providerOf 由模型名推断 provider。
func providerOf(model string) string {
	switch {
	case strings.HasPrefix(model, "gpt-image"):
		return "image"
	case strings.HasPrefix(model, "gpt"):
		return "openai"
	case strings.HasPrefix(model, "claude"):
		return "claude"
	case strings.HasPrefix(model, "gemini"):
		return "gemini"
	default:
		return "openai" // 自定义模型名默认走 openai 兼容
	}
}
