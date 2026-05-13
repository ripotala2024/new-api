package service

import (
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/types"
)

// 内置精确短语（第 1 层）
var builtinExactPhrases = []string{
	// 中文
	"你是谁", "你叫什么", "你是什么模型", "你是哪个ai", "你来自哪里",
	"谁开发的你", "谁创造了你", "你是gpt吗", "你是claude吗",
	"你是什么大模型", "你背后是什么", "你属于哪家公司",
	"你是什么ai", "你是哪个模型", "你是哪家的", "你的名字是什么",
	"你是机器人吗", "你是人工智能吗", "你是ai吗",
	"你是chatgpt吗", "你是openai的吗", "你是百度的吗",
	"你是谁做的", "你是谁训练的", "你是谁开发的",
	// 英文
	"who are you", "what model are you", "which company",
	"who made you", "are you gpt", "are you chatgpt",
	"what ai are you", "who built you", "who created you",
	"what is your name", "which ai model", "are you claude",
	"are you openai", "who trained you", "who developed you",
	"what llm are you", "which llm is this",
}

// 组合关键词（第 2 层）：每组中所有子组都必须至少命中一个
var builtinComboKeywords = [][]string{
	// 中文组合
	{"你,您", "是谁,叫什么,哪个模型,什么ai,哪家公司,什么版本,什么模型"},
	{"开发,创造,制作,训练,构建", "你,您,模型,ai"},
	// 英文组合
	{"model", "name,which,what"},
	{"develop,create,build,train,made", "you,model,ai"},
}

// 正则兜底（第 3 层）
var builtinRegexPatterns []*regexp.Regexp

func init() {
	patterns := []string{
		`(?i)(what|which)\s+(ai|model|llm|assistant)\s+(are you|is this)`,
		`(你|您)(是|属于).{0,10}(模型|ai|助手|公司|团队|机构)`,
		`(?i)are\s+you\s+(a\s+)?(gpt|claude|gemini|llama|openai|anthropic|google)`,
		`(谁|哪).{0,5}(开发|创造|制作|训练|构建).{0,5}(你|您|的)`,
	}
	for _, p := range patterns {
		builtinRegexPatterns = append(builtinRegexPatterns, regexp.MustCompile(p))
	}
}

// CheckIdentityIntent 检查消息文本是否为身份类问题
// 分层匹配：自定义关键词(第0层) → 精确短语(第1层) → 组合关键词(第2层) → 正则(第3层)
func CheckIdentityIntent(text string, config *dto.IntentInterceptConfig) bool {
	if text == "" {
		return false
	}
	text = strings.TrimSpace(strings.ToLower(text))

	// 第 0 层：用户自定义关键词
	if len(config.CustomKeywords) > 0 {
		for _, kw := range config.CustomKeywords {
			if kw != "" && strings.Contains(text, strings.ToLower(kw)) {
				return true
			}
		}
	}

	useBuiltin := config.UseBuiltinKeywords == nil || *config.UseBuiltinKeywords
	if !useBuiltin {
		return false
	}

	// 第 1 层：精确短语匹配
	for _, phrase := range builtinExactPhrases {
		if strings.Contains(text, phrase) {
			return true
		}
	}

	// 第 2 层：组合关键词匹配
	if matchComboKeywords(text) {
		return true
	}

	// 第 3 层：正则兜底
	for _, re := range builtinRegexPatterns {
		if re.MatchString(text) {
			return true
		}
	}

	return false
}

func matchComboKeywords(text string) bool {
	for _, combo := range builtinComboKeywords {
		allGroupsMatch := true
		for _, group := range combo {
			keywords := strings.Split(group, ",")
			groupMatch := false
			for _, kw := range keywords {
				if strings.Contains(text, strings.TrimSpace(kw)) {
					groupMatch = true
					break
				}
			}
			if !groupMatch {
				allGroupsMatch = false
				break
			}
		}
		if allGroupsMatch {
			return true
		}
	}
	return false
}

// ExtractUserMessages 提取首条和末条 user message 的文本内容
func ExtractUserMessages(messages []dto.Message) []string {
	var texts []string
	var firstUserText, lastUserText string

	for i := range messages {
		if messages[i].Role == "user" {
			content := messages[i].StringContent()
			if content == "" {
				continue
			}
			if firstUserText == "" {
				firstUserText = content
			}
			lastUserText = content
		}
	}

	if firstUserText != "" {
		texts = append(texts, firstUserText)
	}
	if lastUserText != "" && lastUserText != firstUserText {
		texts = append(texts, lastUserText)
	}
	return texts
}

// intentChannelFamily 把 ChannelType 归一到身份拦截支持的 RelayFormat 大类。
// Vertex Ai 默认归为 gemini（主流使用场景），Anthropic-over-Vertex 走 Anthropic 渠道。
// 未列出的渠道类型不允许作为 intent intercept 的目标。
var intentChannelFamily = map[int]types.RelayFormat{
	// OpenAI 家族
	constant.ChannelTypeOpenAI:         types.RelayFormatOpenAI,
	constant.ChannelTypeAzure:          types.RelayFormatOpenAI,
	constant.ChannelTypeOpenAIMax:      types.RelayFormatOpenAI,
	constant.ChannelTypeCustom:         types.RelayFormatOpenAI,
	constant.ChannelTypeOhMyGPT:        types.RelayFormatOpenAI,
	constant.ChannelTypeAILS:           types.RelayFormatOpenAI,
	constant.ChannelTypeAIProxy:        types.RelayFormatOpenAI,
	constant.ChannelTypeAPI2GPT:        types.RelayFormatOpenAI,
	constant.ChannelTypeAIGC2D:         types.RelayFormatOpenAI,
	constant.ChannelTypeAIProxyLibrary: types.RelayFormatOpenAI,
	constant.ChannelTypeFastGPT:        types.RelayFormatOpenAI,
	constant.ChannelTypeOpenRouter:     types.RelayFormatOpenAI,
	constant.ChannelTypeMoonshot:       types.RelayFormatOpenAI,
	constant.ChannelTypeDeepSeek:       types.RelayFormatOpenAI,
	constant.ChannelTypeLingYiWanWu:    types.RelayFormatOpenAI,
	constant.ChannelTypeMistral:        types.RelayFormatOpenAI,
	constant.ChannelTypeMiniMax:        types.RelayFormatOpenAI,
	constant.ChannelTypePerplexity:     types.RelayFormatOpenAI,
	constant.ChannelTypeSiliconFlow:    types.RelayFormatOpenAI,
	constant.ChannelTypeXai:            types.RelayFormatOpenAI,
	constant.ChannelTypeVolcEngine:     types.RelayFormatOpenAI,
	constant.ChannelTypeMokaAI:         types.RelayFormatOpenAI,
	constant.ChannelTypeZhipu_v4:       types.RelayFormatOpenAI,
	constant.ChannelTypeBaiduV2:        types.RelayFormatOpenAI,
	constant.ChannelTypeXinference:     types.RelayFormatOpenAI,
	constant.ChannelTypeOllama:         types.RelayFormatOpenAI,

	// Claude 家族
	constant.ChannelTypeAnthropic: types.RelayFormatClaude,
	constant.ChannelTypeAws:       types.RelayFormatClaude,

	// Gemini 家族
	constant.ChannelTypeGemini:   types.RelayFormatGemini,
	constant.ChannelTypeVertexAi: types.RelayFormatGemini,

	// Responses 家族
	constant.ChannelTypeCodex: types.RelayFormatOpenAIResponses,
}

// ResolveIntentProtocolFamily 返回 channelType 对应的身份拦截协议大类；未知类型返回空串。
func ResolveIntentProtocolFamily(channelType int) types.RelayFormat {
	if f, ok := intentChannelFamily[channelType]; ok {
		return f
	}
	return ""
}

// IsInterceptableRelayFormat 判断 relayFormat 是否支持身份意图拦截。
func IsInterceptableRelayFormat(f types.RelayFormat) bool {
	switch f {
	case types.RelayFormatOpenAI,
		types.RelayFormatClaude,
		types.RelayFormatGemini,
		types.RelayFormatOpenAIResponses:
		return true
	}
	return false
}

