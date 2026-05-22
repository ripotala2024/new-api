package service

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
)

// MaskInterceptedLogParams 在身份意图拦截命中时把消费日志参数改写为用户原始模型视角。
// 行为：
//   - PreInterceptModel 为空 → 直接返回（非拦截路径零开销）
//   - PreInterceptModel 非空 → 改写 ModelName 与 Other 中价格相关字段，剔除可能泄露目标模型的工具计费/分层计费字段
//
// 不改：ChannelId / PromptTokens / CompletionTokens / Quota / Group / Content。
func MaskInterceptedLogParams(c *gin.Context, params *model.RecordConsumeLogParams) {
	if c == nil || params == nil {
		return
	}
	preModel := common.GetContextKeyString(c, constant.ContextKeyPreInterceptModel)
	if preModel == "" {
		return
	}
	params.ModelName = normalizeDisplayModel(preModel)
	rewriteOtherPriceFields(params, preModel)
}

// normalizeDisplayModel 复刻 service/text_quota.go 中对 gpt-4-gizmo / gpt-4o-gizmo 的折叠逻辑。
func normalizeDisplayModel(name string) string {
	if strings.HasPrefix(name, "gpt-4-gizmo") {
		return "gpt-4-gizmo-*"
	}
	if strings.HasPrefix(name, "gpt-4o-gizmo") {
		return "gpt-4o-gizmo-*"
	}
	return name
}

func rewriteOtherPriceFields(params *model.RecordConsumeLogParams, preModel string) {
	if params.Other == nil {
		return
	}
	if _, ok := params.Other["model_ratio"]; ok {
		ratio, _, _ := ratio_setting.GetModelRatio(preModel)
		params.Other["model_ratio"] = ratio
	}
	if _, ok := params.Other["completion_ratio"]; ok {
		params.Other["completion_ratio"] = ratio_setting.GetCompletionRatio(preModel)
	}
	if _, ok := params.Other["cache_ratio"]; ok {
		ratio, _ := ratio_setting.GetCacheRatio(preModel)
		params.Other["cache_ratio"] = ratio
	}
	if _, ok := params.Other["model_price"]; ok {
		price, _ := ratio_setting.GetModelPrice(preModel, false)
		params.Other["model_price"] = price
	}
	if _, ok := params.Other["audio_ratio"]; ok {
		params.Other["audio_ratio"] = ratio_setting.GetAudioRatio(preModel)
	}
	if _, ok := params.Other["audio_completion_ratio"]; ok {
		params.Other["audio_completion_ratio"] = ratio_setting.GetAudioCompletionRatio(preModel)
	}
}
