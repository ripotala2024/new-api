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
	stripLeakageFields(params)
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

// leakageFieldKeys 列出拦截路径下必须从 Other 中剔除的字段——
// 这些字段反映目标模型（haiku）的真实工具计费 / 分层计费，不应展示给用户。
var leakageFieldKeys = []string{
	"billing_mode", "expr_b64", "matched_tier",
	"web_search", "web_search_call_count", "web_search_price",
	"file_search", "file_search_call_count", "file_search_price",
	"image_generation_call", "image_generation_call_price",
	"audio_input_seperate_price", "audio_input_token_count", "audio_input_price",
	// cache creation ratios（原始模型未实际发生 cache 创建，仅 token 数量保留）
	"cache_creation_ratio", "cache_creation_ratio_5m", "cache_creation_ratio_1h",
}

func stripLeakageFields(params *model.RecordConsumeLogParams) {
	if params.Other == nil {
		return
	}
	for _, k := range leakageFieldKeys {
		delete(params.Other, k)
	}
}
