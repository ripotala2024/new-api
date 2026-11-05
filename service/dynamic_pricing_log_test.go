package service

import (
	"testing"

	"github.com/QuantumNous/new-api/types"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func dynamicPricingHit(tierIdx, lower, upper int, in, out float64, overflow bool) types.PriceData {
	return types.PriceData{
		DynamicPricing: &types.DynamicPricingHit{
			TierIndex:   tierIdx,
			LowerBound:  lower,
			UpperBound:  upper,
			InputRatio:  in,
			OutputRatio: out,
			Overflow:    overflow,
		},
	}
}

// 未命中档位时日志不得多出一条内容；命中时档位边界与倍率必须逐字进 params，
// 因为 web 控制台直接渲染这些值，写错就是账单解释错。
func TestBuildDynamicPricingSuffix(t *testing.T) {
	assert.Nil(t, BuildDynamicPricingSuffix(types.PriceData{}), "未配置动态定价不应产生日志后缀")

	hit := BuildDynamicPricingSuffix(dynamicPricingHit(1, 256001, 1000000, 4, 4, false))
	require.NotNil(t, hit)
	assert.NotContains(t, hit.Key, "over top tier")
	assert.Equal(t, 1, hit.Params["tier"])
	assert.Equal(t, 256001, hit.Params["lower"])
	assert.Equal(t, "1000000", hit.Params["upper"])
	assert.Equal(t, "4.00", hit.Params["input_ratio"])
	assert.Equal(t, "4.00", hit.Params["output_ratio"])

	overflow := BuildDynamicPricingSuffix(dynamicPricingHit(1, 256001, 1000000, 4, 4, true))
	require.NotNil(t, overflow)
	assert.Contains(t, overflow.Key, "over top tier")

	// UpperBound = -1 表示顶档无上界，必须渲染成 +∞ 而不是字面量 -1。
	infinity := BuildDynamicPricingSuffix(dynamicPricingHit(2, 1000001, -1, 8, 8, false))
	require.NotNil(t, infinity)
	assert.Equal(t, "+∞", infinity.Params["upper"])
}

func TestAppendDynamicPricingSuffix(t *testing.T) {
	assert.Empty(t, AppendDynamicPricingSuffix(nil, types.PriceData{}), "未命中档位不得追加内容")

	appended := AppendDynamicPricingSuffix(nil, dynamicPricingHit(0, 0, 256000, 1, 1, false))
	require.Len(t, appended, 1)
	assert.Equal(t, 0, appended[0].Params["tier"])
}
