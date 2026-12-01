package errmon

import (
	"context"
	"log/slog"
	"time"
)

// alertGate 是事件维度的告警收敛状态机：首报后静默，开启再次告警时按新报错条数重新放行。
// SQLite 读失败记 log 后放行（宁多报不漏报），不中断轮询。
type alertGate struct {
	store  *Store
	logger *slog.Logger
	now    func() int64
}

// alertDecision 是一次放行的附带信息，供告警文案渲染。
type alertDecision struct {
	Seq     int   // 第几次告警；0 表示次序未知（读库失败降级）
	NewLogs int64 // 再次告警时，上次推送后窗口内新增的报错条数；首报为 0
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

// Allow 决定该事件告警此刻是否放行发送，放行时同步推进收敛记录（次数、时间、日志水位）。
func (g *alertGate) Allow(ctx context.Context, ev Event, cfg Config) (bool, alertDecision) {
	now := g.nowSec()
	st, found, err := g.store.GetAlertState(ctx, ev.ID)
	if err != nil {
		g.warn("alert gate read failed", ev.ID, err)
		return true, alertDecision{}
	}
	var newLogs int64
	if found && !st.Acked && cfg.RealertEnabled() {
		since := now - int64(cfg.RealertWindowMin)*60
		// last_seen 是事件下日志的最大发生时间，早于窗口说明窗口内必然没有新报错，免查库。
		if ev.LastSeen < since {
			return false, alertDecision{}
		}
		// 计数失败不重发：首报已发过，此处放行会在库异常期间每轮都推一次。
		if newLogs, err = g.store.CountNewEventLogs(ctx, ev.ID, st.LastLogID, since); err != nil {
			g.warn("alert gate count failed", ev.ID, err)
			return false, alertDecision{}
		}
	}
	ok, seq := NextSend(st, found, newLogs, cfg)
	if !ok {
		return false, alertDecision{}
	}
	if !found {
		st = AlertState{EventID: ev.ID, FirstAt: now}
	}
	st.SentCount = seq
	st.LastAt = now
	// 水位取放行时刻的最大日志 id：本次已报告的报错不再计入下一轮。
	// 读失败沿用旧水位，最坏是下一轮把同一批再算一次，仍好过漏报。
	if maxID, err := g.store.MaxEventLogID(ctx, ev.ID); err != nil {
		g.warn("alert gate watermark read failed", ev.ID, err)
	} else if maxID > st.LastLogID {
		st.LastLogID = maxID
	}
	if err := g.store.UpsertAlertState(ctx, st); err != nil {
		g.warn("alert gate write failed", ev.ID, err)
	}
	return true, alertDecision{Seq: seq, NewLogs: newLogs}
}

// Resolve 事件处置后删记录=重置，下次再触发重新从首报开始。
func (g *alertGate) Resolve(ctx context.Context, eventID int64) {
	if err := g.store.DeleteAlertState(ctx, eventID); err != nil {
		g.warn("alert gate resolve failed", eventID, err)
	}
}

func (g *alertGate) warn(msg string, eventID int64, err error) {
	if g.logger != nil {
		g.logger.Warn("errmon: "+msg, "event_id", eventID, "err", err)
	}
}
