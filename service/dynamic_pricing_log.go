package service

import (
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/types"
)

// BuildDynamicPricingSuffix 构造结算日志中追加的档位描述。
// 命中时返回一条 common.Message，未命中返回 nil。
//
// 返回 *common.Message 而不是拼好的中文串：上游把消费日志的 Content 从中文字符串
// 换成了 []*common.Message（英文原文做 key + params，由 web 控制台翻译）。
//
// 放在 service 包而不是 relay/helper：上游新版 relay/helper/stream_scanner.go
// import 了 service，而本函数的调用方全在 service（quota.go / text_quota.go），
// 留在 relay/helper 会形成 import 环。档位匹配逻辑仍在 relay/helper/price_dynamic.go。
func BuildDynamicPricingSuffix(priceData types.PriceData) *common.Message {
	dp := priceData.DynamicPricing
	if dp == nil {
		return nil
	}
	upper := "+∞"
	if dp.UpperBound >= 0 {
		upper = fmt.Sprintf("%d", dp.UpperBound)
	}
	key := "Dynamic pricing matched tier #{{tier}} [{{lower}}, {{upper}}], input ratio {{input_ratio}}x, output ratio {{output_ratio}}x"
	if dp.Overflow {
		key += " (over top tier)"
	}
	return common.NewMessage(key, map[string]any{
		"tier":         dp.TierIndex,
		"lower":        dp.LowerBound,
		"upper":        upper,
		"input_ratio":  fmt.Sprintf("%.2f", dp.InputRatio),
		"output_ratio": fmt.Sprintf("%.2f", dp.OutputRatio),
	})
}

// AppendDynamicPricingSuffix 在命中动态档位时把描述追加到日志内容里。
func AppendDynamicPricingSuffix(content []*common.Message, priceData types.PriceData) []*common.Message {
	if suffix := BuildDynamicPricingSuffix(priceData); suffix != nil {
		return append(content, suffix)
	}
	return content
}
