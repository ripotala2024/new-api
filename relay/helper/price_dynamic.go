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
//
// billingModelName 必须与调用方查 modelRatio / completionRatio 时用的键一致。
// 上游把所有 ratio 查询切到 billingModelName（剥掉 -thinking / @ 修饰符后缀），
// 若这里按 OriginModelName 查档位，就会用基础模型的倍率去乘一个未命中的档位。
func applyDynamicPricing(c *gin.Context, info *relaycommon.RelayInfo, billingModelName string, promptTokens int, modelRatio *float64, completionRatio *float64) *types.DynamicPricingHit {
	if info == nil || modelRatio == nil || completionRatio == nil {
		return nil
	}
	if !ratio_setting.HasDynamicPricing(billingModelName) {
		return nil
	}

	tier, tierIdx, overflow, hit := ratio_setting.MatchDynamicPricingTier(billingModelName, promptTokens)
	if !hit {
		return nil
	}

	// 防御：非法倍率不参与覆盖。
	if tier.InputRatio <= 0 {
		logger.LogError(c, fmt.Sprintf(
			"dynamic pricing skipped: model=%s tier#%d has invalid InputRatio=%.4f",
			billingModelName, tierIdx, tier.InputRatio,
		))
		return nil
	}
	if tier.OutputRatio < 0 {
		logger.LogError(c, fmt.Sprintf(
			"dynamic pricing skipped: model=%s tier#%d has invalid OutputRatio=%.4f",
			billingModelName, tierIdx, tier.OutputRatio,
		))
		return nil
	}

	if overflow {
		logger.LogWarn(c, fmt.Sprintf(
			"dynamic pricing overflow: prompt %d exceeds max tier for model %s, billed at top tier #%d",
			promptTokens, billingModelName, tierIdx,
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
		LowerBound:  tier.MinInputTokens,
		UpperBound:  tier.MaxInputTokens, // -1 表示 +∞
		InputRatio:  tier.InputRatio,
		OutputRatio: tier.OutputRatio,
		Overflow:    overflow,
	}
	return hitInfo
}

// BuildDynamicPricingSuffix 已移到 service 包（service/dynamic_pricing_log.go）。
// 原因：上游新版 relay/helper/stream_scanner.go import 了 service，而该函数的全部
// 调用方都在 service 里（quota.go / text_quota.go），留在本包会形成 import 环。
// 本包只保留档位匹配与倍率覆盖逻辑。
