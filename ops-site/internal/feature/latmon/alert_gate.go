package latmon

import (
	"context"
	"log/slog"
	"time"
)

// alertGate 是事件维度的告警收敛状态机，规则与 errmon / userbalance 一致
// （1 报立即 → +5min → +30min → 静默）。三处推同一个钉钉群，节奏必须统一。
// SQLite 读写失败记 log 后放行（宁多报不漏报），不中断轮询。
type alertGate struct {
	store  *Store
	logger *slog.Logger
	now    func() int64
}

func newAlertGate(store *Store, logger *slog.Logger) *alertGate {
	return &alertGate{store: store, logger: logger}
}

func (g *alertGate) nowSec() int64 {
	if g.now != nil {
		return g.now()
	}
	return time.Now().Unix()
}

// Allow 决定该事件告警此刻是否放行发送；放行时返回 (true, 第几报 1..3)。
// seq=0 表示次序未知（读库失败降级），文案不加尾注。
func (g *alertGate) Allow(ctx context.Context, eventID int64) (bool, int) {
	now := g.nowSec()
	st, found, err := g.store.GetAlertState(ctx, eventID)
	if err != nil {
		g.warn("alert gate read failed", eventID, err)
		return true, 0
	}
	ok, seq := NextSend(st, found, now)
	if !ok {
		return false, 0
	}
	if !found {
		st = AlertState{EventID: eventID, FirstAt: now}
	}
	st.SentCount = seq
	st.LastAt = now
	if err := g.store.UpsertAlertState(ctx, st); err != nil {
		g.warn("alert gate write failed", eventID, err)
	}
	return true, seq
}

// Resolve 事件处置后删记录=重置，下次再触发重新走 1→2→3。
func (g *alertGate) Resolve(ctx context.Context, eventID int64) {
	if err := g.store.DeleteAlertState(ctx, eventID); err != nil {
		g.warn("alert gate resolve failed", eventID, err)
	}
}

func (g *alertGate) warn(msg string, eventID int64, err error) {
	if g.logger != nil {
		g.logger.Warn("latmon: "+msg, "event_id", eventID, "err", err)
	}
}
