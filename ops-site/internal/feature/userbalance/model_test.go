package userbalance

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestEffectiveThreshold 覆盖阈值优先级：对象覆盖 > 站点同类型默认 > 0（不告警）。
func TestEffectiveThreshold(t *testing.T) {
	cfg := StationConfig{UserThreshold: 5_000_000, TokenThreshold: 1_500_000}
	cases := []struct {
		name string
		w    Watch
		cfg  StationConfig
		want int64
	}{
		{"用户走站点用户档", Watch{Kind: KindUser}, cfg, 5_000_000},
		{"令牌走站点令牌档", Watch{Kind: KindToken}, cfg, 1_500_000},
		{"对象覆盖优先于站点默认", Watch{Kind: KindToken, Threshold: 99_000_000}, cfg, 99_000_000},
		{"站点未配则不告警", Watch{Kind: KindUser}, StationConfig{}, 0},
		{"站点未配但对象覆盖仍生效", Watch{Kind: KindUser, Threshold: 2_500_000}, StationConfig{}, 2_500_000},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, EffectiveThreshold(c.w, c.cfg))
		})
	}
}

func TestEffectiveExpiryDays(t *testing.T) {
	cfg := StationConfig{ExpiryDays: 7}
	assert.Equal(t, 7, EffectiveExpiryDays(Watch{Kind: KindToken}, cfg), "无覆盖时用站点默认")
	assert.Equal(t, 30, EffectiveExpiryDays(Watch{Kind: KindToken, ExpiryDays: 30}, cfg), "覆盖优先")
	assert.Equal(t, 0, EffectiveExpiryDays(Watch{Kind: KindToken}, StationConfig{}), "都未配则不告警")
}

// TestStateOf 锁定阈值边界：恰好等于阈值算充足（>= 语义），与 datasource 侧口径一致。
// 两端都是 quota 原始整数，不涉及任何换算。
func TestStateOf(t *testing.T) {
	assert.Equal(t, stateOK, StateOf(5_000_000, 0), "阈值 0 视为未配置，恒 ok")
	assert.Equal(t, stateOK, StateOf(0, 0), "阈值 0 时余额 0 也不告警")
	assert.Equal(t, stateOK, StateOf(5_000_000, 5_000_000), "恰好等于阈值算充足")
	assert.Equal(t, stateBelow, StateOf(4_999_999, 5_000_000), "差 1 quota 即告警")
	assert.Equal(t, stateBelow, StateOf(0, 5_000_000))
	assert.Equal(t, stateBelow, StateOf(-1_000, 5_000_000), "负余额（欠费）同样告警")
}

// TestExpiryStateOf 覆盖永不过期、未配天数、已过期、临期与充裕五种情形。
func TestExpiryStateOf(t *testing.T) {
	const now = int64(1_000_000)
	const day = int64(86400)
	cases := []struct {
		name      string
		expiredAt int64
		days      int
		want      string
	}{
		{"永不过期(-1)恒 ok", neverExpire, 7, expiryOK},
		{"过期时间为 0 视为未设置", 0, 7, expiryOK},
		{"未配临期天数则不判", now + day, 0, expiryOK},
		{"已过期", now - day, 7, expiryExpired},
		{"恰好此刻过期算已过期", now, 7, expiryExpired},
		{"剩 3 天在 7 天窗口内", now + 3*day, 7, expirySoon},
		{"恰好 7 天算临期(边界含)", now + 7*day, 7, expirySoon},
		{"剩 8 天超出窗口", now + 8*day, 7, expiryOK},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, ExpiryStateOf(c.expiredAt, now, c.days))
		})
	}
}

// TestNextSendFirstReportWhenNoRecord 无记录即首报。这条同时承担了原「边沿检测」的
// 职责：条件消失时记录被 Resolve 删掉，再次触发就是新一轮首报。新加入名单且已欠费的
// 对象也靠这条拿到第一条告警。
func TestNextSendFirstReportWhenNoRecord(t *testing.T) {
	ok, seq := NextSend(AlertState{}, false, 1000)
	assert.True(t, ok)
	assert.Equal(t, 1, seq)
}

// TestNextSendRespectsGaps 锁定收敛节奏：第 2 报门槛 5 分钟、第 3 报门槛 30 分钟。
// 门槛数值必须与 datasource 一致——两处推同一个钉钉群。
func TestNextSendRespectsGaps(t *testing.T) {
	const base = int64(10_000)
	cases := []struct {
		name    string
		st      AlertState
		now     int64
		wantOK  bool
		wantSeq int
	}{
		{"第2报未到5分钟", AlertState{SentCount: 1, LastAt: base}, base + 299, false, 0},
		{"第2报恰好5分钟", AlertState{SentCount: 1, LastAt: base}, base + 300, true, 2},
		{"第3报未到30分钟", AlertState{SentCount: 2, LastAt: base}, base + 1799, false, 0},
		{"第3报恰好30分钟", AlertState{SentCount: 2, LastAt: base}, base + 1800, true, 3},
		{"已发满3报永久静默", AlertState{SentCount: 3, LastAt: base}, base + 999999, false, 0},
		{"人工确认后静默", AlertState{SentCount: 1, LastAt: base, Acked: true}, base + 999999, false, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ok, seq := NextSend(c.st, true, c.now)
			assert.Equal(t, c.wantOK, ok)
			assert.Equal(t, c.wantSeq, seq)
		})
	}
}

// TestAlertTypeOf 判定态到告警类型的映射：两类可同时触发（余额不足且临期）。
func TestAlertTypeOf(t *testing.T) {
	assert.Equal(t, []string{AlertTypeBalance}, AlertTypeOf(stateBelow, expiryOK))
	assert.Equal(t, []string{AlertTypeExpiry}, AlertTypeOf(stateOK, expirySoon))
	assert.Equal(t, []string{AlertTypeExpiry}, AlertTypeOf(stateOK, expiryExpired))
	assert.Equal(t, []string{AlertTypeBalance, AlertTypeExpiry},
		AlertTypeOf(stateBelow, expirySoon), "两类可同时触发")
	assert.Empty(t, AlertTypeOf(stateOK, expiryOK), "都正常时无告警")
}

// TestConvergenceGapsMatchDatasource 门槛常量本身即契约，被改动应当有人察觉。
func TestConvergenceGapsMatchDatasource(t *testing.T) {
	assert.Equal(t, 300, alertSecondGapSec, "第 2 报门槛应为 5 分钟")
	assert.Equal(t, 1800, alertThirdGapSec, "第 3 报门槛应为 30 分钟")
	assert.Equal(t, 3, alertMaxSends, "最多三报")
}

// TestGroupInt 锁定千分位分组边界：负额度（欠费）不能把负号也当数字分组。
func TestGroupInt(t *testing.T) {
	cases := map[int64]string{
		0: "0", 5: "5", 100: "100", 1000: "1,000",
		999_999: "999,999", 1_000_000: "1,000,000",
		-1_234_567: "-1,234,567", -100: "-100",
	}
	for in, want := range cases {
		assert.Equal(t, want, groupInt(in))
	}
}

// TestGroupFloat2 金额两位小数 + 千分位。
func TestGroupFloat2(t *testing.T) {
	assert.Equal(t, "8,026.58", groupFloat2(8026.58))
	assert.Equal(t, "0.00", groupFloat2(0))
	assert.Equal(t, "1,000,000.00", groupFloat2(1000000))
	assert.Equal(t, "-49.00", groupFloat2(-49))
	assert.Equal(t, "49.00", groupFloat2(49.004), "四舍五入到两位")
}
