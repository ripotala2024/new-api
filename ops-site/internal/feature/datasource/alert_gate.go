package datasource

import (
	"context"
	"log/slog"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// 告警类型枚举（与 alert_state.alert_type 列取值一致）。
const (
	alertTypeBalance     = "balance"
	alertTypeQueryFailed = "query_failed"
	alertTypeCaptcha     = "captcha"
	alertTypeAuthExpired = "auth_expired"
)

// 收敛门槛：第 2 报距上次 ≥5 分钟，第 3 报距上次 ≥30 分钟，之后静默。
const (
	alertSecondGapSec = 300
	alertThirdGapSec  = 1800
	alertMaxSends     = 3
)

// alertGate 是 (站点, 告警类型) 维度的收敛状态机。
// 调用方只拿 (放行?, 第几报)，全部节奏规则内聚于 Allow。
// 出错策略：SQLite 读写失败记 log 后放行（宁多报不漏报），不中断轮询。
type alertGate struct {
	store  *datasourcestore.Store
	logger *slog.Logger
	now    nowFunc // nil 时用真实时钟
}

func newAlertGate(store *datasourcestore.Store, logger *slog.Logger) *alertGate {
	return &alertGate{store: store, logger: logger}
}

func (g *alertGate) nowSec() int64 {
	if g.now != nil {
		return g.now()
	}
	return nowSecUpstream()
}

// Allow 决定该告警此刻是否放行发送；放行时返回 (true, 第几报 1..3)。
// seq=0 表示次序未知（gate 读库失败降级），文案不加尾注。
func (g *alertGate) Allow(ctx context.Context, targetID int64, alertType string) (bool, int) {
	now := g.nowSec()
	st, found, err := g.store.GetAlertState(ctx, targetID, alertType)
	if err != nil {
		g.warn("alert gate read failed", targetID, alertType, err)
		return true, 0
	}
	if !found {
		st = datasourcestore.AlertState{TargetID: targetID, AlertType: alertType,
			FirstAt: now, LastAt: now, SentCount: 1}
		if err := g.store.UpsertAlertState(ctx, st); err != nil {
			g.warn("alert gate write failed", targetID, alertType, err)
		}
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
	st.SentCount++
	st.LastAt = now
	if err := g.store.UpsertAlertState(ctx, st); err != nil {
		g.warn("alert gate write failed", targetID, alertType, err)
	}
	return true, st.SentCount
}

// Resolve 条件消失，删记录=重置，下次触发重新走 1→2→3。
func (g *alertGate) Resolve(ctx context.Context, targetID int64, alertType string) {
	if err := g.store.DeleteAlertState(ctx, targetID, alertType); err != nil {
		g.warn("alert gate resolve failed", targetID, alertType, err)
	}
}

// Ack 站点全部活跃告警提前静默；记录仍由 Resolve 在条件消失时清除。
func (g *alertGate) Ack(ctx context.Context, targetID int64) error {
	return g.store.AckAlertStates(ctx, targetID)
}

func (g *alertGate) warn(msg string, targetID int64, alertType string, err error) {
	if g.logger != nil {
		g.logger.Warn(msg, "target", targetID, "type", alertType, "err", err)
	}
}
