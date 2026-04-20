package helper

import (
	"fmt"

	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

// applyDynamicPricing 尝试根据 promptTokens 匹配动态档位，并原地覆盖 modelRatio / completionRatio。
//
// 返回：
//   - 命中档位：返回 *DynamicPricingHit，调用方写入 PriceData.DynamicPricing；
//   - 未配置 / 空 tiers / 非法倍率：返回 nil，两个 ratio 保持基础值不变。
//
// 注意：本函数在「非 usePrice」分支调用（静态按次价命中时不应调用）。
func applyDynamicPricing(c *gin.Context, info *relaycommon.RelayInfo, promptTokens int, modelRatio *float64, completionRatio *float64) *types.DynamicPricingHit {
	if info == nil || modelRatio == nil || completionRatio == nil {
		return nil
	}
	if !ratio_setting.HasDynamicPricing(info.OriginModelName) {
		return nil
	}

	tier, tierIdx, overflow, hit := ratio_setting.MatchDynamicPricingTier(info.OriginModelName, promptTokens)
	if !hit {
		return nil
	}

	// 防御：非法倍率不参与覆盖。
	if tier.InputRatio <= 0 {
		logger.LogError(c, fmt.Sprintf(
			"dynamic pricing skipped: model=%s tier#%d has invalid InputRatio=%.4f",
			info.OriginModelName, tierIdx, tier.InputRatio,
		))
		return nil
	}
	if tier.OutputRatio < 0 {
		logger.LogError(c, fmt.Sprintf(
			"dynamic pricing skipped: model=%s tier#%d has invalid OutputRatio=%.4f",
			info.OriginModelName, tierIdx, tier.OutputRatio,
		))
		return nil
	}

	if overflow {
		logger.LogWarn(c, fmt.Sprintf(
			"dynamic pricing overflow: prompt %d exceeds max tier for model %s, billed at top tier #%d",
			promptTokens, info.OriginModelName, tierIdx,
		))
	}

	baseModelRatio := *modelRatio
	baseCompletionRatio := *completionRatio

	// modelRatio' = baseModelRatio * tier.InputRatio
	*modelRatio = baseModelRatio * tier.InputRatio
	// completionRatio' = baseCompletionRatio * (tier.OutputRatio / tier.InputRatio)
	// 使得 finalOutput = completion * modelRatio' * completionRatio'
	//                 = completion * baseModelRatio * baseCompletionRatio * tier.OutputRatio
	*completionRatio = baseCompletionRatio * (tier.OutputRatio / tier.InputRatio)

	hitInfo := &types.DynamicPricingHit{
		TierIndex:   tierIdx,
		LowerBound:  ratio_setting.LowerBoundOfTier(info.OriginModelName, tierIdx),
		UpperBound:  tier.MaxInputTokens,
		InputRatio:  tier.InputRatio,
		OutputRatio: tier.OutputRatio,
		Overflow:    overflow,
	}
	if hitInfo.UpperBound <= 0 {
		hitInfo.UpperBound = -1 // 统一 +∞ 表示
	}
	return hitInfo
}

// BuildDynamicPricingSuffix 构造结算日志中追加的档位描述。
// 命中时返回形如 "，动态定价命中档位#1 [256001, 1000000] 输入倍率 4.00x 输出倍率 4.00x"；
// 未命中返回空字符串。Overflow 会在尾部追加「(超档兜底)」标记。
func BuildDynamicPricingSuffix(priceData types.PriceData) string {
	dp := priceData.DynamicPricing
	if dp == nil {
		return ""
	}
	upper := "+∞"
	if dp.UpperBound > 0 {
		upper = fmt.Sprintf("%d", dp.UpperBound)
	}
	suffix := fmt.Sprintf("，动态定价命中档位#%d [%d, %s] 输入倍率 %.2fx 输出倍率 %.2fx",
		dp.TierIndex, dp.LowerBound, upper, dp.InputRatio, dp.OutputRatio)
	if dp.Overflow {
		suffix += " (超档兜底)"
	}
	return suffix
}
