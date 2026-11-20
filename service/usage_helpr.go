package service

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/gin-gonic/gin"
)

//func GetPromptTokens(textRequest dto.GeneralOpenAIRequest, relayMode int) (int, error) {
//	switch relayMode {
//	case constant.RelayModeChatCompletions:
//		return CountTokenMessages(textRequest.Messages, textRequest.Model)
//	case constant.RelayModeCompletions:
//		return CountTokenInput(textRequest.Prompt, textRequest.Model), nil
//	case constant.RelayModeModerations:
//		return CountTokenInput(textRequest.Input, textRequest.Model), nil
//	}
//	return 0, errors.New("unknown relay mode")
//}

// IsChannelEstimateTokenBillingDisabled 判断上下文中的渠道是否关闭了预估 token 计费。
// 未显式配置时默认返回 false（即开启预估 token 计费）。
func IsChannelEstimateTokenBillingDisabled(c *gin.Context) bool {
	if c == nil {
		return false
	}
	v, exists := common.GetContextKey(c, constant.ContextKeyChannelEstimateTokenBilling)
	if !exists {
		return false
	}
	enabled, ok := v.(bool)
	return ok && !enabled
}

func ResponseText2Usage(c *gin.Context, responseText string, modeName string, promptTokens int) *dto.Usage {
	common.SetContextKey(c, constant.ContextKeyLocalCountTokens, true)
	if IsChannelEstimateTokenBillingDisabled(c) {
		return &dto.Usage{}
	}
	usage := &dto.Usage{}
	usage.PromptTokens = promptTokens
	usage.CompletionTokens = EstimateTokenByModel(modeName, responseText)
	usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	return usage
}

func ValidUsage(usage *dto.Usage) bool {
	return usage != nil && (usage.PromptTokens != 0 || usage.CompletionTokens != 0)
}
