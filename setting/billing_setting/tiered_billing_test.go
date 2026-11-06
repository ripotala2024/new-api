package billing_setting

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestYunwuDefaultsAndAdministratorOverrides(t *testing.T) {
	previous := billingSetting
	t.Cleanup(func() { billingSetting = previous })
	billingSetting = BillingSetting{BillingMode: map[string]string{}, BillingExpr: map[string]string{}}
	assert.Equal(t, BillingModeTieredExpr, GetBillingMode(YunwuGrokLiteModel))
	expr, ok := GetBillingExpr(YunwuGrokLiteModel)
	require.True(t, ok)
	assert.Equal(t, YunwuGrokLiteExpr, expr)
	assert.Equal(t, expr, GetBillingExprCopy()[YunwuGrokLiteModel])
	assert.Equal(t, BillingModeTieredExpr, GetBillingModeCopy()[YunwuGrokLiteModel])
	require.NoError(t, SmokeTestExpr(expr))

	billingSetting.BillingExpr[YunwuGrokLiteModel] = `tier("custom", (u("seconds") ?? 0) * 0.1)`
	expr, ok = GetBillingExpr(YunwuGrokLiteModel)
	require.True(t, ok)
	assert.Equal(t, billingSetting.BillingExpr[YunwuGrokLiteModel], expr)
	assert.Equal(t, expr, GetBillingExprCopy()[YunwuGrokLiteModel])
	billingSetting.BillingMode[YunwuGrokLiteModel] = BillingModeRatio
	assert.Equal(t, BillingModeRatio, GetBillingMode(YunwuGrokLiteModel))
	assert.Equal(t, BillingModeRatio, GetBillingModeCopy()[YunwuGrokLiteModel])
	assert.Equal(t, BillingModeRatio, GetBillingMode("grok-imagine-video-1.5-lite"))
	_, ok = GetBillingExpr("grok-imagine-video-1.5-lite")
	assert.False(t, ok)
}
