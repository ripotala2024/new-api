package modeltest

import "strings"

const (
	modeText  = "text"
	modeImage = "image"

	protocolOpenAIChat      = "openai-chat"
	protocolOpenAIResponses = "openai-responses"
	protocolClaudeMessages  = "claude-messages"
	protocolGeminiContent   = "gemini-content"
	protocolOpenAIImages    = "openai-images"
	protocolGeminiImage     = "gemini-image"
	protocolMiniMaxImage    = "minimax-image"
)

// ModelOption 一个可快速填入的候选模型。
type ModelOption struct {
	Name     string `json:"name"`
	Mode     string `json:"mode"`
	Protocol string `json:"protocol"`
}

// Category 模型分类。
type Category struct {
	Key    string        `json:"key"`
	Label  string        `json:"label"`
	Models []ModelOption `json:"models"`
}

// builtinCatalog 内置模型名单，随官方更新集中维护（spec §7.7）。
func builtinCatalog() []Category {
	return []Category{
		textCategory("gpt", "GPT 系", protocolOpenAIResponses,
			"gpt-6.1-sol", "gpt-6-astra", "gpt-6-luna", "gpt-6-sol",
			"gpt-5.6-luna", "gpt-5.6-sol", "gpt-5.6-terra"),
		textCategory("claude", "Claude 系", protocolClaudeMessages,
			"claude-opus-5-5", "claude-opus-5", "claude-opus-4-8",
			"claude-sonnet-5-5", "claude-sonnet-5", "claude-sonnet-4-6",
			"claude-haiku-5-5", "claude-haiku-4-5", "claude-fable-5-2", "claude-fable-5-1"),
		textCategory("gemini", "Gemini 系", protocolGeminiContent,
			"gemini-4-carbon", "gemini-4-argon", "gemini-4-helium",
			"gemini-3.1-pro", "gemini-3.0-flash"),
		textCategory("deepseek", "DeepSeek", protocolOpenAIChat,
			"deepseek-v4.1-flash", "deepseek-v4-flash", "deepseek-v4-pro"),
		textCategory("kimi", "Kimi", protocolOpenAIChat,
			"kimi-k3.1-pro", "kimi-k3.1-pro-highspeed", "kimi-k3"),
		textCategory("glm", "GLM / 智谱", protocolOpenAIChat, "glm-5.1"),
		textCategory("qwen", "通义千问", protocolOpenAIChat,
			"qwen4-max", "qwen3.7-plus", "qwen3.8-flash"),
		textCategory("minimax", "MiniMax", protocolOpenAIChat,
			"MiniMax-M3.1-Flash", "MiniMax-M3"),
		textCategory("doubao", "豆包", protocolOpenAIResponses, "doubao-seed-2-1-pro-260628"),
		textCategory("hunyuan", "混元", protocolOpenAIChat,
			"hunyuan-a13b", "hunyuan-vision-1.5-instruct"),
		{Key: "img", Label: "画图", Models: []ModelOption{
			{Name: "gpt-image-2", Mode: modeImage, Protocol: protocolOpenAIImages},
			{Name: "MiniMax-H3-Image", Mode: modeImage, Protocol: protocolMiniMaxImage},
			{Name: "MiniMax-H3-Image-Highspeed", Mode: modeImage, Protocol: protocolMiniMaxImage},
		}},
	}
}

func textCategory(key, label, protocol string, names ...string) Category {
	models := make([]ModelOption, 0, len(names))
	for _, name := range names {
		models = append(models, ModelOption{Name: name, Mode: modeText, Protocol: protocol})
	}
	return Category{Key: key, Label: label, Models: models}
}

func validateSelection(mode, protocol string) bool {
	allowed := map[string]map[string]bool{
		modeText: {
			protocolOpenAIChat: true, protocolOpenAIResponses: true,
			protocolClaudeMessages: true, protocolGeminiContent: true,
		},
		modeImage: {
			protocolOpenAIImages: true, protocolGeminiImage: true, protocolMiniMaxImage: true,
		},
	}
	return allowed[mode][protocol]
}

// providerOf 仅作为未显式指定协议时的兼容回退。
func providerOf(model string) string {
	switch {
	case strings.HasPrefix(model, "gpt-image"):
		return protocolOpenAIImages
	case strings.HasPrefix(model, "claude"):
		return protocolClaudeMessages
	case strings.HasPrefix(model, "gemini"):
		return protocolGeminiContent
	default:
		return protocolOpenAIChat
	}
}
