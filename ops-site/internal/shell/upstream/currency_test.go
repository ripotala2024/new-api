package upstream

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestCurrencyDisplayScale 锁定四种展示口径的换算规则，与主站前端 currency.ts 一致：
// 这是运管端「业务站显示啥就显示啥」的核心，改错会让页面金额与业务站对不上。
func TestCurrencyDisplayScale(t *testing.T) {
	cases := []struct {
		name       string
		cfg        CurrencyConfig
		quota      int64
		wantDisp   float64
		wantSymbol string
		wantTokens bool
	}{
		{
			name:       "USD 默认基数",
			cfg:        CurrencyConfig{QuotaPerUnit: 500000, QuotaDisplayType: QuotaDisplayUSD},
			quota:      5_000_000,
			wantDisp:   10, // 5M / 500000 * 1
			wantSymbol: "$",
		},
		{
			name:       "CNY 按 usd_exchange_rate",
			cfg:        CurrencyConfig{QuotaPerUnit: 500000, QuotaDisplayType: QuotaDisplayCNY, USDExchangeRate: 7},
			quota:      582_404_217,
			wantDisp:   8153.659038, // 582404217/500000*7；用户在业务站看到约 ¥8153.66
			wantSymbol: "¥",
		},
		{
			name:       "CUSTOM 用自定义符号与汇率",
			cfg:        CurrencyConfig{QuotaPerUnit: 500000, QuotaDisplayType: QuotaDisplayCustom, CustomCurrencySymbol: "€", CustomCurrencyExchangeRate: 0.9},
			quota:      5_000_000,
			wantDisp:   9, // 10 USD * 0.9
			wantSymbol: "€",
		},
		{
			name:       "TOKENS 不换算",
			cfg:        CurrencyConfig{QuotaPerUnit: 500000, QuotaDisplayType: QuotaDisplayTokens},
			quota:      1_234_567,
			wantDisp:   1234567,
			wantTokens: true,
		},
		{
			name:       "缺省 display_type 视为 USD",
			cfg:        CurrencyConfig{QuotaPerUnit: 500000},
			quota:      500000,
			wantDisp:   1,
			wantSymbol: "$",
		},
		{
			name:       "quota_per_unit 缺失回落 500000",
			cfg:        CurrencyConfig{QuotaDisplayType: QuotaDisplayUSD},
			quota:      500000,
			wantDisp:   1,
			wantSymbol: "$",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, symbol, isTokens := c.cfg.DisplayScale()
			assert.Equal(t, c.wantTokens, isTokens)
			if !isTokens {
				assert.Equal(t, c.wantSymbol, symbol)
			}
			assert.InDelta(t, c.wantDisp, c.cfg.QuotaToDisplay(c.quota), 0.01)
		})
	}
}

// TestDisplayToQuotaRoundTrip 显示货币 → quota → 显示货币应基本还原，
// 保证用户按显示货币填的阈值存成 quota 后判定口径不漂。
func TestDisplayToQuotaRoundTrip(t *testing.T) {
	cfg := CurrencyConfig{QuotaPerUnit: 500000, QuotaDisplayType: QuotaDisplayCNY, USDExchangeRate: 7}
	// 用户填 ¥70 → quota 5,000,000 → 回显 ¥70。
	q := cfg.DisplayToQuota(70)
	assert.Equal(t, int64(5_000_000), q)
	assert.InDelta(t, 70.0, cfg.QuotaToDisplay(q), 0.01)
}

// TestDisplayToQuotaTokensMode TOKENS 模式阈值即 quota 本身，不做换算。
func TestDisplayToQuotaTokensMode(t *testing.T) {
	cfg := CurrencyConfig{QuotaPerUnit: 500000, QuotaDisplayType: QuotaDisplayTokens}
	assert.Equal(t, int64(1_000_000), cfg.DisplayToQuota(1_000_000))
	assert.Equal(t, float64(1_000_000), cfg.QuotaToDisplay(1_000_000))
}
