package datasource

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLookupRPAAdapter_Neko 锁定 Neko 抽取 JS 的实测协议契约。
// 2026-08 起站点 axios 拦截器强制签名头，只带 cookie 会 200+「未登录」，旧适配器落到 no-balance。
// 以下每一项都是连真实站点实测确认的：
//   - 路径 /api/usage/summary，签名 path 是相对路径 /usage/summary（不含 baseURL）；
//   - 签名 = SHA256(ts+nonce+path+secret).hex[:16]，secret 硬编码 "nekoneko"；
//   - success:false 必须映射 auth-expired（而非 no-balance），queryRPABalance 才能识别会话失效。
func TestLookupRPAAdapter_Neko(t *testing.T) {
	adapter, ok := lookupRPAAdapter("neko")
	require.True(t, ok, "neko adapter should exist")
	assert.Equal(t, "neko", adapter.Name)
	assert.False(t, adapter.ReloadBeforeExtract, "Neko is API-based, no reload needed")

	js := adapter.Extract
	assert.Contains(t, js, "/api/usage/summary", "余额接口")
	assert.Contains(t, js, "X-Timestamp", "签名时间戳头")
	assert.Contains(t, js, "X-Nonce", "签名随机数头")
	assert.Contains(t, js, "X-Sign", "签名头")
	assert.Contains(t, js, "nekoneko", "前端硬编码的签名 secret")
	assert.Contains(t, js, "crypto.subtle", "SHA-256 走 WebCrypto")
	assert.Contains(t, js, "auth-expired", "会话失效哨兵")
	assert.Contains(t, js, "success===false", "业务层未登录必须识别，不能落到 no-balance")
}

// TestRPAAdapterNames_ContainsNeko 验证 rpaAdapterNames 包含 neko。
func TestRPAAdapterNames_ContainsNeko(t *testing.T) {
	names := rpaAdapterNames()
	assert.Contains(t, names, "neko", "adapter names should include neko")
}

// TestLookupRPAAdapter_UniAIX 锁定 UniAIX 抽取 JS 的实测协议契约。
// UniAIX 于 2026-08 从 www.uniaix.com 迁到 www.uniaix.ai 并换成 Vue3 自研站（非 new-api），
// 以下每一项都是连真实站点实测确认的，改错任一项都会让采集静默取到错值而非报错：
//   - 余额与四窗消耗走两个 console 接口，非 DOM 抽取，故不得开 ReloadBeforeExtract；
//   - 消耗优先取 total_cost_original（放大 1e9 的整数原值），仅在其缺失时退到两位小数的 total_cost；
//   - 日界必须显式按 UTC+8（+288e5 ms）算，RPA 容器时区是 Etc/UTC，用本地时区会把"今日"错开 8 小时。
func TestLookupRPAAdapter_UniAIX(t *testing.T) {
	adapter, ok := lookupRPAAdapter("uniaix")
	require.True(t, ok, "uniaix adapter should exist")
	assert.Equal(t, "uniaix", adapter.Name)
	assert.False(t, adapter.ReloadBeforeExtract, "UniAIX 走接口抽取，刷新页面只会拖慢采集")

	js := adapter.Extract
	assert.Contains(t, js, "/api/console/wallet", "余额接口")
	assert.Contains(t, js, "/api/console/call-logs/statistics", "消耗统计接口")
	assert.Contains(t, js, "localStorage.getItem('token')", "鉴权取 localStorage.token")
	assert.Contains(t, js, "Bearer ", "鉴权头为 Bearer")
	assert.Contains(t, js, "total_cost_original", "优先取 1e9 放大的高精度原值")
	assert.Contains(t, js, "288e5", "日界须按 UTC+8 显式计算")
	// 双币种：wallet 同时给 rmb_balance/usd_balance，JS 需自行择一，避免混币累加。
	assert.Contains(t, js, "rmb_balance")
	assert.Contains(t, js, "usd_balance")
	// 会话失效须走 no-token/auth-expired 哨兵，queryRPABalance 才能识别成 RPAAuthExpiredError。
	assert.Contains(t, js, "no-token")
	assert.Contains(t, js, "auth-expired")
}

// TestRPAAdapterNames_ContainsUniAIX 验证 uniaix 出现在适配器名单（前端下拉与 Create 校验都依赖它）。
func TestRPAAdapterNames_ContainsUniAIX(t *testing.T) {
	assert.Contains(t, rpaAdapterNames(), "uniaix")
}

// TestLookupRPAAdapter_Unknown 验证未知 adapter 返回 false。
func TestLookupRPAAdapter_Unknown(t *testing.T) {
	_, ok := lookupRPAAdapter("nonexistent")
	assert.False(t, ok, "unknown adapter should return false")
}

// TestRPAAdapterNames_NotEmpty 验证至少有一个 adapter 注册。
func TestRPAAdapterNames_NotEmpty(t *testing.T) {
	names := rpaAdapterNames()
	assert.NotEmpty(t, names, "should have at least one adapter")
}

// TestLookupRPAAdapter_ICodeEasy 锁定 I Code Easy 抽取 JS 的实测协议契约。
// icodeeasy.cc 是 Next.js 静态导出 + 自研 Go 后端，不属于 new-api / sub2api 任何一类，
// 以下每一项都是连真实站点实测确认的，改错任一项都会让采集静默取到错值而非报错：
//   - 余额与消耗走两个自研接口，非 DOM 抽取，故不得开 ReloadBeforeExtract；
//   - 消耗必须取 cost_rmb 而非 cost_usd：两者比率约 0.3，远离真实汇率，说明 cost_usd 是
//     上游原价参考值，只有 cost_rmb 与 balance 同币种（页面显示「余额: ¥」）。取错口径会
//     让消耗虚高 3 倍且与余额差值对不上账；
//   - 本月须按 UTC+8 的月份前缀匹配 date（形如 "08-31"，无年份），RPA 容器时区是 Etc/UTC，
//     用本地时区跨月会错 8 小时。
func TestLookupRPAAdapter_ICodeEasy(t *testing.T) {
	adapter, ok := lookupRPAAdapter("icodeeasy")
	require.True(t, ok, "icodeeasy adapter should exist")
	assert.Equal(t, "icodeeasy", adapter.Name)
	assert.False(t, adapter.ReloadBeforeExtract, "icodeeasy 走接口抽取，刷新页面只会拖慢采集")

	js := adapter.Extract
	assert.Contains(t, js, "/api/user/profile", "余额接口")
	assert.Contains(t, js, "/api/user/usage/daily", "逐日消耗接口")
	assert.Contains(t, js, "localStorage.getItem('token')", "鉴权取 localStorage.token（JWT）")
	assert.Contains(t, js, "Bearer ", "鉴权头为 Bearer")
	assert.Contains(t, js, "cost_rmb", "消耗须取与余额同币种的 cost_rmb")
	assert.NotContains(t, js, "cost_usd", "cost_usd 是上游原价参考值，取它会让消耗虚高约 3 倍")
	assert.Contains(t, js, "288e5", "本月月份前缀须按 UTC+8 显式计算")
	// 会话失效须走 no-token/auth-expired 哨兵，queryRPABalance 才能识别成 RPAAuthExpiredError。
	assert.Contains(t, js, "no-token")
	assert.Contains(t, js, "auth-expired")
}

// TestRPAAdapterNames_ContainsICodeEasy 验证 icodeeasy 出现在适配器名单（前端下拉与 Create 校验都依赖它）。
func TestRPAAdapterNames_ContainsICodeEasy(t *testing.T) {
	assert.Contains(t, rpaAdapterNames(), "icodeeasy")
}
