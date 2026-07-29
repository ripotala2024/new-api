package userbalance

import (
	"context"
	"log/slog"
)

// alertGate 是 (监控对象, 告警类型) 维度的收敛状态机。
//
// 与 datasource.alertGate 同规则、同门槛（1 → +5min → +30min → 静默），差别只在键：
// 那边对象是单个 target_id，这里是 (station_id, kind, object_id)。两处推同一个钉钉群，
// 故节奏必须一致，否则接收方无法形成稳定预期。
//
// 出错策略同样对齐：SQLite 读写失败记 log 后放行（宁多报不漏报），不中断轮询。
type alertGate struct {
	store  *Store
	logger *slog.Logger
	now    func() int64 // nil 时用真实时钟
}

func newAlertGate(store *Store, logger *slog.Logger) *alertGate {
	return &alertGate{store: store, logger: logger}
}

func (g *alertGate) nowSec() int64 {
	if g.now != nil {
		return g.now()
	}
	return nowSec()
}

// Allow 决定该告警此刻是否放行发送；放行时返回 (true, 第几报 1..3)。
// seq=0 表示次序未知（读库失败降级），文案不加尾注。
// detail 是触发时的判定态（below/soon/expired），随状态一起存供页面展示。
func (g *alertGate) Allow(ctx context.Context, k stateKey, alertType, detail string) (bool, int) {
	now := g.nowSec()
	st, found, err := g.store.GetAlertState(ctx, k, alertType)
	if err != nil {
		g.warn("alert gate read failed", k, alertType, err)
		return true, 0
	}
	ok, seq := NextSend(st, found, now)
	if !ok {
		return false, 0
	}
	if !found {
		st = AlertState{StationID: k.StationID, Kind: k.Kind, ObjectID: k.ObjectID,
			AlertType: alertType, FirstAt: now}
	}
	st.SentCount = seq
	st.LastAt = now
	st.Detail = detail
	if err := g.store.UpsertAlertState(ctx, st); err != nil {
		g.warn("alert gate write failed", k, alertType, err)
	}
	return true, seq
}

// Resolve 条件消失，删记录=重置，下次触发重新走 1→2→3。
func (g *alertGate) Resolve(ctx context.Context, k stateKey, alertType string) {
	if err := g.store.DeleteAlertState(ctx, k, alertType); err != nil {
		g.warn("alert gate resolve failed", k, alertType, err)
	}
}

// Ack 把某对象全部活跃告警提前静默；记录仍由 Resolve 在条件消失时清除。
func (g *alertGate) Ack(ctx context.Context, k stateKey) error {
	return g.store.AckAlertStates(ctx, k)
}

func (g *alertGate) warn(msg string, k stateKey, alertType string, err error) {
	if g.logger != nil {
		g.logger.Warn("userbalance: "+msg,
			"station", k.StationID, "kind", k.Kind, "object_id", k.ObjectID,
			"type", alertType, "err", err)
	}
}
