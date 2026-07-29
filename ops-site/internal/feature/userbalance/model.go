package userbalance

import "time"

// 监控对象类型。
const (
	KindUser  = "user"
	KindToken = "token"
)

// 余额态。
const (
	stateOK    = "ok"
	stateBelow = "below"
)

// 过期态（仅令牌有意义）。
const (
	expiryOK      = "ok"
	expirySoon    = "soon"
	expiryExpired = "expired"
)

// neverExpire 是主站令牌「永不过期」的哨兵值（Token.ExpiredTime = -1）。
const neverExpire = -1

// defaultQuotaPerUnit 是主站 quota→USD 的缺省换算基数；取不到 /api/status 时回落此值。
const defaultQuotaPerUnit = 500000.0

// StationConfig 是一个站点的默认阈值配置。零值表示未配置（不告警）。
type StationConfig struct {
	StationID      string  `json:"station_id"`
	UserThreshold  float64 `json:"user_threshold"`  // 用户余额阈值（USD）
	TokenThreshold float64 `json:"token_threshold"` // 令牌余额阈值（USD）
	ExpiryDays     int     `json:"expiry_days"`     // 令牌临期提前告警天数
	UpdatedAt      int64   `json:"updated_at"`
}

// Watch 是监控名单中的一条。Threshold/ExpiryDays 为 0 时回落站点默认。
type Watch struct {
	ID         int64   `json:"id"`
	StationID  string  `json:"station_id"`
	Kind       string  `json:"kind"`
	ObjectID   int64   `json:"object_id"`
	ObjectName string  `json:"object_name"`
	Owner      string  `json:"owner"`
	Threshold  float64 `json:"threshold"`
	ExpiryDays int     `json:"expiry_days"`
	Enabled    bool    `json:"enabled"`
	CreatedAt  int64   `json:"created_at"`
}

// 告警类型枚举（与 ub_alert_state.alert_type 列取值一致）。
// 只有两类：额度不足与令牌过期；对齐 datasource 的 alertType* 命名风格。
const (
	AlertTypeBalance = "balance"
	AlertTypeExpiry  = "expiry"
)

// 收敛门槛：第 2 报距上次 ≥5 分钟，第 3 报距上次 ≥30 分钟，之后静默。
// 数值与 datasource.alertSecondGapSec/alertThirdGapSec/alertMaxSends 一致——
// 两处监控推同一个钉钉群，节奏不统一会让接收方无法形成稳定预期。
const (
	alertSecondGapSec = 300
	alertThirdGapSec  = 1800
	alertMaxSends     = 3
)

// AlertState 是 (对象, 告警类型) 的收敛状态：已发次数、时间与人工确认位。
type AlertState struct {
	StationID string `json:"station_id"`
	Kind      string `json:"kind"`
	ObjectID  int64  `json:"object_id"`
	AlertType string `json:"alert_type"`
	FirstAt   int64  `json:"first_at"`
	LastAt    int64  `json:"last_at"`
	SentCount int    `json:"sent_count"`
	Acked     bool   `json:"acked"`
	Detail    string `json:"detail"` // 触发时的判定态：below / soon / expired
}

// CheckResult 是一个对象最近一次采集结果，与收敛状态解耦持久化。
type CheckResult struct {
	StationID string  `json:"station_id"`
	Kind      string  `json:"kind"`
	ObjectID  int64   `json:"object_id"`
	Balance   float64 `json:"balance"`
	State     string  `json:"state"`
	CheckedAt int64   `json:"checked_at"`
}

// EffectiveThreshold 返回一条名单实际生效的余额阈值：对象覆盖优先，否则用站点默认。
// 两者都 <=0 时返回 0，表示不做余额告警。
func EffectiveThreshold(w Watch, cfg StationConfig) float64 {
	if w.Threshold > 0 {
		return w.Threshold
	}
	switch w.Kind {
	case KindToken:
		return cfg.TokenThreshold
	default:
		return cfg.UserThreshold
	}
}

// EffectiveExpiryDays 返回一条名单实际生效的临期天数：对象覆盖优先，否则用站点默认。
// 返回 0 表示不做临期告警。
func EffectiveExpiryDays(w Watch, cfg StationConfig) int {
	if w.ExpiryDays > 0 {
		return w.ExpiryDays
	}
	return cfg.ExpiryDays
}

// QuotaToUSD 把主站内部额度单位换算成 USD。perUnit <=0 时回落 defaultQuotaPerUnit，
// 避免上游 /api/status 缺字段时除零得出 +Inf 而误判所有对象欠费。
func QuotaToUSD(quota int64, perUnit float64) float64 {
	if perUnit <= 0 {
		perUnit = defaultQuotaPerUnit
	}
	return float64(quota) / perUnit
}

// StateOf 余额二态判定：threshold<=0 视为未配阈值恒为 ok；balance < threshold 为 below。
// 与 datasource.StateOf 语义一致（>= 阈值即非告警），保持两处监控口径统一。
func StateOf(balance, threshold float64) string {
	if threshold <= 0 {
		return stateOK
	}
	if balance < threshold {
		return stateBelow
	}
	return stateOK
}

// ExpiryStateOf 判定令牌过期态。expiredAt=-1（永不过期）或 days<=0（未配）恒为 ok。
// 已过期返回 expired，剩余时间在 days 天内返回 soon。
func ExpiryStateOf(expiredAt, nowSec int64, days int) string {
	if expiredAt == neverExpire || expiredAt <= 0 || days <= 0 {
		return expiryOK
	}
	if expiredAt <= nowSec {
		return expiryExpired
	}
	if expiredAt-nowSec <= int64(days)*int64(24*time.Hour/time.Second) {
		return expirySoon
	}
	return expiryOK
}

// NextSend 依据当前收敛状态决定此刻是否放行发送，放行时返回第几报（1..3）。
// 纯函数，不碰存储，便于直接测；调用方（alertGate）负责读写状态。
//
// 语义与 datasource.alertGate.Allow 一致：
//   - 无记录（found=false）→ 首报放行，返回 1。这同时承担了原「边沿检测」的职责：
//     条件消失时记录被删，再次触发即视为新一轮首报。
//   - 已人工确认（Acked）或已发满 alertMaxSends → 静默。
//   - 未到间隔门槛 → 静默。第 2 报门槛 5 分钟，第 3 报门槛 30 分钟。
func NextSend(st AlertState, found bool, now int64) (bool, int) {
	if !found {
		return true, 1
	}
	if st.Acked || st.SentCount >= alertMaxSends {
		return false, 0
	}
	gap := int64(alertSecondGapSec)
	if st.SentCount == 2 {
		gap = alertThirdGapSec
	}
	if now-st.LastAt < gap {
		return false, 0
	}
	return true, st.SentCount + 1
}

// AlertTypeOf 把判定态映射到告警类型；返回空串表示该态无需告警。
func AlertTypeOf(balanceState, expiryState string) []string {
	var out []string
	if balanceState == stateBelow {
		out = append(out, AlertTypeBalance)
	}
	if expiryState == expirySoon || expiryState == expiryExpired {
		out = append(out, AlertTypeExpiry)
	}
	return out
}
