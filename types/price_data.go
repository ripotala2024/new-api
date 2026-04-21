package types

import "fmt"

type GroupRatioInfo struct {
	GroupRatio        float64
	GroupSpecialRatio float64
	HasSpecialRatio   bool
}

// DynamicPricingHit 描述本次请求命中的动态档位信息。
// 命中时填充到 PriceData.DynamicPricing，未命中时该字段为 nil。
type DynamicPricingHit struct {
	TierIndex   int     `json:"tier_index"`
	LowerBound  int     `json:"lower_bound"`        // 闭区间下界；第 0 档为 0
	UpperBound  int     `json:"upper_bound"`        // 闭区间上界；+∞ 档输出 -1
	InputRatio  float64 `json:"input_ratio"`
	OutputRatio float64 `json:"output_ratio"`
	Overflow    bool    `json:"overflow,omitempty"` // 超出最高档、按最高档兜底时为 true
}

type PriceData struct {
	FreeModel            bool
	ModelPrice           float64
	ModelRatio           float64
	CompletionRatio      float64
	CacheRatio           float64
	CacheCreationRatio   float64
	CacheCreation5mRatio float64
	CacheCreation1hRatio float64
	ImageRatio           float64
	AudioRatio           float64
	AudioCompletionRatio float64
	OtherRatios          map[string]float64
	UsePrice             bool
	Quota                int // 按次计费的最终额度（MJ / Task）
	QuotaToPreConsume    int // 按量计费的预消耗额度
	GroupRatioInfo       GroupRatioInfo
	DynamicPricing       *DynamicPricingHit // 命中动态档位时填充
}

func (p *PriceData) AddOtherRatio(key string, ratio float64) {
	if p.OtherRatios == nil {
		p.OtherRatios = make(map[string]float64)
	}
	if ratio <= 0 {
		return
	}
	p.OtherRatios[key] = ratio
}

func (p *PriceData) ToSetting() string {
	base := fmt.Sprintf("ModelPrice: %f, ModelRatio: %f, CompletionRatio: %f, CacheRatio: %f, GroupRatio: %f, UsePrice: %t, CacheCreationRatio: %f, CacheCreation5mRatio: %f, CacheCreation1hRatio: %f, QuotaToPreConsume: %d, ImageRatio: %f, AudioRatio: %f, AudioCompletionRatio: %f", p.ModelPrice, p.ModelRatio, p.CompletionRatio, p.CacheRatio, p.GroupRatioInfo.GroupRatio, p.UsePrice, p.CacheCreationRatio, p.CacheCreation5mRatio, p.CacheCreation1hRatio, p.QuotaToPreConsume, p.ImageRatio, p.AudioRatio, p.AudioCompletionRatio)
	if p.DynamicPricing != nil {
		dp := p.DynamicPricing
		upper := "+∞"
		if dp.UpperBound >= 0 {
			upper = fmt.Sprintf("%d", dp.UpperBound)
		}
		base += fmt.Sprintf(", DynamicPricing[tier#%d (%d,%s] in=%.2fx out=%.2fx overflow=%t]", dp.TierIndex, dp.LowerBound, upper, dp.InputRatio, dp.OutputRatio, dp.Overflow)
	}
	return base
}
