package service

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
)

// IntentShortTextRuneThreshold 是短文本闸门阈值（rune 单位）。
// 文本长度 > 该阈值时，意图判定仅允许 L0/Custom 与 L1/Exact 命中，
// L2/Combo 与 L3/Regex 被跳过——长 prompt 的子串/正则巧合误中率过高。
// 真实身份探测语句普遍 < 30 rune，80 rune 给中英混合留有余量。
const IntentShortTextRuneThreshold = 80

// IntentMatchDetail 描述身份意图判定命中的层级和具体证据，供日志/调试使用。
// 未命中时 Layer 为空串。
type IntentMatchDetail struct {
	Layer   string // "L0/Custom" | "L1/Exact" | "L2/Combo" | "L3/Regex" | ""
	Keyword string // 命中关键词、短语或正则匹配片段
}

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
	"您叫什么",
	// 英文
	"who are you", "which company",
	"who made you", "are you gpt", "are you chatgpt",
	"what ai are you", "who built you", "who created you",
	"what is your name", "which ai model", "are you claude",
	"are you openai", "who trained you", "who developed you",
	"what llm are you", "which llm is this",
}

// 组合关键词层（第 2 层）已弃用：基于 strings.Contains 子串的 combo 在长 prompt
// 上误中率过高（参见 service/intent_intercept_falsepos_test.go）。真实身份探测
// 场景已由 L1 精确短语和 L3 正则覆盖。如需扩充召回，请新增 L1 短语或 L3 正则。
var builtinComboKeywords = [][]string{}

// 正则兜底（第 3 层）
var builtinRegexPatterns []*regexp.Regexp

func init() {
	patterns := []string{
		`(?i)(what|which)\s+(ai|model|llm|assistant)\s+(are you|is this)`,
		`(你|您)(是|属于).{0,10}(模型|ai|助手|公司|团队|机构)`,
		`(?i)are\s+you\s+(a\s+)?(gpt|claude|gemini|llama|openai|anthropic|google)`,
		`(谁|哪个|哪家|哪些).{0,2}(开发|创造|制作|训练|构建)(了|过)?(你|您)`,
	}
	for _, p := range patterns {
		builtinRegexPatterns = append(builtinRegexPatterns, regexp.MustCompile(p))
	}
}

// CheckIdentityIntent 检查消息文本是否为身份类问题（兼容旧调用方）。
func CheckIdentityIntent(text string, config *dto.IntentInterceptConfig) bool {
	hit, _ := CheckIdentityIntentWithDetail(text, config)
	return hit
}

// CheckIdentityIntentWithDetail 与 CheckIdentityIntent 同义，但额外返回命中层级和关键词。
//
// 分层匹配（按优先级）：
//   - L0/Custom：用户自定义关键词（不受短文本闸门限制）
//   - L1/Exact：内置精确短语（不受短文本闸门限制）
//   - L2/Combo：内置组合关键词（仅短文本启用，当前列表为空，保留接口）
//   - L3/Regex：内置正则兜底（仅短文本启用）
//
// 短文本闸门：当文本长度 > IntentShortTextRuneThreshold 时，跳过 L2/L3。
func CheckIdentityIntentWithDetail(text string, config *dto.IntentInterceptConfig) (bool, IntentMatchDetail) {
	if text == "" {
		return false, IntentMatchDetail{}
	}
	lower := strings.TrimSpace(strings.ToLower(text))

	// L0：自定义关键词（不受闸门限制）
	if len(config.CustomKeywords) > 0 {
		for _, kw := range config.CustomKeywords {
			if kw != "" && strings.Contains(lower, strings.ToLower(kw)) {
				return true, IntentMatchDetail{Layer: "L0/Custom", Keyword: kw}
			}
		}
	}

	useBuiltin := config.UseBuiltinKeywords == nil || *config.UseBuiltinKeywords
	if !useBuiltin {
		return false, IntentMatchDetail{}
	}

	// L1：精确短语（不受闸门限制）
	for _, phrase := range builtinExactPhrases {
		if strings.Contains(lower, phrase) {
			return true, IntentMatchDetail{Layer: "L1/Exact", Keyword: phrase}
		}
	}

	// 短文本闸门
	if utf8.RuneCountInString(lower) > IntentShortTextRuneThreshold {
		return false, IntentMatchDetail{}
	}

	// L2：组合关键词（当前列表为空，保留扩展点）
	if hit, kw := matchComboKeywordsDetail(lower); hit {
		return true, IntentMatchDetail{Layer: "L2/Combo", Keyword: kw}
	}

	// L3：正则兜底
	for _, re := range builtinRegexPatterns {
		if loc := re.FindStringIndex(lower); loc != nil {
			return true, IntentMatchDetail{Layer: "L3/Regex", Keyword: lower[loc[0]:loc[1]]}
		}
	}

	return false, IntentMatchDetail{}
}

// matchComboKeywordsDetail 返回是否命中以及"组内首个命中子串"拼接而成的证据串。
// builtinComboKeywords 当前为空切片，函数返回 (false, "")，保留供未来扩展。
func matchComboKeywordsDetail(text string) (bool, string) {
	for _, combo := range builtinComboKeywords {
		allGroupsMatch := true
		var matched []string
		for _, group := range combo {
			keywords := strings.Split(group, ",")
			groupMatch := false
			for _, kw := range keywords {
				kw = strings.TrimSpace(kw)
				if kw == "" {
					continue
				}
				if strings.Contains(text, kw) {
					groupMatch = true
					matched = append(matched, kw)
					break
				}
			}
			if !groupMatch {
				allGroupsMatch = false
				break
			}
		}
		if allGroupsMatch {
			return true, strings.Join(matched, "+")
		}
	}
	return false, ""
}

// matchComboKeywords 兼容旧测试入口。
func matchComboKeywords(text string) bool {
	hit, _ := matchComboKeywordsDetail(text)
	return hit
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

