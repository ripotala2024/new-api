package userbalance

import (
	"context"
	"log/slog"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// PollJob 周期采集：遍历有名单的站点 → 拉全量用户/令牌 → 名单内对象判阈值/临期 →
// 经 alertGate 收敛后告警（1 → +5min → +30min → 静默）。
// 故障隔离：单站失败只记 log 并继续，不影响其余站点。
type PollJob struct {
	store    *Store
	stations *station.Registry
	collect  *collector
	notify   notify.DingTalk
	gate     *alertGate
	logger   *slog.Logger
	now      func() int64
}

// runOnce 跑一轮。先按站点聚合名单，只采集有名单的站点，避免对没配监控的站点做无谓全量拉取。
func (j *PollJob) runOnce(ctx context.Context) error {
	watches, err := j.store.ListWatches(ctx, "")
	if err != nil {
		return err
	}
	byStation := map[string][]Watch{}
	for _, w := range watches {
		if !w.Enabled {
			continue
		}
		byStation[w.StationID] = append(byStation[w.StationID], w)
	}
	if len(byStation) == 0 {
		return nil
	}
	for _, st := range j.stations.All() {
		ws, ok := byStation[st.ID]
		if !ok {
			continue
		}
		j.pollStation(ctx, st, ws)
	}
	return nil
}

// pollStation 采集单站并对其名单做判定 + 收敛告警。
// gate 未注入时兜底构造一个：宁可让收敛降级，也不能让调度器 panic 拖垮整个 job goroutine。
func (j *PollJob) pollStation(ctx context.Context, st station.Station, ws []Watch) {
	if j.gate == nil {
		j.gate = newAlertGate(j.store, j.logger)
	}
	cfg, err := j.store.GetStationConfig(ctx, st.ID)
	if err != nil {
		j.warn("读站点配置失败", "station", st.ID, "err", err)
		return
	}
	snap := j.collect.collectStation(ctx, st.ID, st.Name)
	if snap.Err != nil {
		j.warn("采集失败", "station", st.ID, "err", snap.Err)
		return
	}
	if snap.UsersTrunc || snap.TokensTrunc {
		j.warn("对象数超过分页上限，本轮部分对象未采集",
			"station", st.ID, "users_truncated", snap.UsersTrunc, "tokens_truncated", snap.TokensTrunc)
	}

	// 按 kind+object_id 建索引，名单逐条查表，避免对每条名单做一次线性扫描。
	index := map[stateKey]ObjectView{}
	for _, v := range snap.Users {
		index[stateKey{st.ID, KindUser, v.ObjectID}] = v
	}
	for _, v := range snap.Tokens {
		index[stateKey{st.ID, KindToken, v.ObjectID}] = v
	}

	now := j.nowSec()
	for _, w := range ws {
		key := stateKey{st.ID, w.Kind, w.ObjectID}
		obj, ok := index[key]
		if !ok {
			// 对象已被删除，或是被禁用的令牌（采集阶段已跳过）。两种情况都无需告警；
			// 保留名单条目由运维决定是否清理，此处只记录。
			j.warn("名单对象未参与采集（已删除或令牌已禁用）",
				"station", st.ID, "kind", w.Kind, "object_id", w.ObjectID)
			continue
		}
		j.evaluate(ctx, st, w, obj, cfg, snap.Currency, key, now)
	}
}

// evaluate 对单个对象做余额 + 临期两项判定，各自经 gate 收敛后告警。
// 条件消失时 Resolve 删掉对应收敛记录，下次再触发重新走三报。
// cur 用于把 quota 阈值/余额换算成告警文案里的显示金额。
func (j *PollJob) evaluate(ctx context.Context, st station.Station, w Watch,
	obj ObjectView, cfg StationConfig, cur upstream.CurrencyConfig, key stateKey, now int64) {

	// —— 余额判定 ——
	// 无限额度令牌没有「余额不足」语义，跳过余额判定但仍参与临期判定。
	balState := stateOK
	threshold := EffectiveThreshold(w, cfg)
	if !obj.Unlimited {
		balState = StateOf(obj.Quota, threshold)
	}
	if balState == stateBelow {
		if ok, seq := j.gate.Allow(ctx, key, AlertTypeBalance, balState); ok {
			j.sendBalanceAlert(ctx, st, w, obj, threshold, cur, seq)
		}
	} else {
		j.gate.Resolve(ctx, key, AlertTypeBalance)
	}

	// —— 临期判定（仅令牌；用户无过期概念） ——
	expState := expiryOK
	if w.Kind == KindToken {
		expState = ExpiryStateOf(obj.ExpiredTime, now, EffectiveExpiryDays(w, cfg))
	}
	if expState == expirySoon || expState == expiryExpired {
		if ok, seq := j.gate.Allow(ctx, key, AlertTypeExpiry, expState); ok {
			j.sendExpiryAlert(ctx, st, obj, now, expState == expiryExpired, seq)
		}
	} else {
		j.gate.Resolve(ctx, key, AlertTypeExpiry)
	}

	if err := j.store.UpsertCheck(ctx, CheckResult{
		StationID: st.ID, Kind: w.Kind, ObjectID: w.ObjectID,
		Balance: obj.Quota, State: balState, CheckedAt: now,
	}); err != nil {
		j.warn("写采集结果失败", "station", st.ID, "kind", w.Kind, "object_id", w.ObjectID, "err", err)
	}
}

// sendBalanceAlert 按对象类型选用对应告警模板。seq 为收敛次序，渲进文案尾注。
// 余额与阈值先按该站显示口径换算成金额文本（如 "¥8,026.58"），再交模板，
// 让告警里的数字与用户在业务站看到的一致。
func (j *PollJob) sendBalanceAlert(ctx context.Context, st station.Station, w Watch,
	obj ObjectView, threshold int64, cur upstream.CurrencyConfig, seq int) {
	if j.notify == nil {
		return
	}
	balTxt := formatMoney(cur, obj.Quota)
	thTxt := formatMoney(cur, threshold)
	var md string
	if w.Kind == KindToken {
		md = alert.TokenBalanceMarkdown(st.Name, obj.Name, obj.Owner, balTxt, thTxt, seq)
	} else {
		md = alert.UserBalanceMarkdown(st.Name, obj.Name, balTxt, thTxt, seq)
	}
	if err := j.notify.Send(ctx, md); err != nil {
		j.warn("余额告警发送失败", "station", st.ID, "object", obj.Name, "err", err)
	}
}

// formatMoney 把 quota 按站点显示口径渲染成带符号金额文本，供告警文案复用。
// TOKENS 模式显示整数 quota（带千分位），货币模式显示两位小数。
func formatMoney(cur upstream.CurrencyConfig, quota int64) string {
	_, symbol, isTokens := cur.DisplayScale()
	if isTokens {
		return groupInt(quota)
	}
	return symbol + groupFloat2(cur.QuotaToDisplay(quota))
}

// sendExpiryAlert 发令牌临期/已过期告警。seq 为收敛次序。
func (j *PollJob) sendExpiryAlert(ctx context.Context, st station.Station, obj ObjectView,
	now int64, expired bool, seq int) {
	if j.notify == nil {
		return
	}
	daysLeft := int((obj.ExpiredTime - now) / int64(24*time.Hour/time.Second))
	expireAt := time.Unix(obj.ExpiredTime, 0).Format("2006-01-02 15:04")
	md := alert.TokenExpiryMarkdown(st.Name, obj.Name, obj.Owner, expireAt, daysLeft, expired, seq)
	if err := j.notify.Send(ctx, md); err != nil {
		j.warn("临期告警发送失败", "station", st.ID, "object", obj.Name, "err", err)
	}
}

func (j *PollJob) warn(msg string, args ...any) {
	if j.logger != nil {
		j.logger.Warn("userbalance: "+msg, args...)
	}
}

func (j *PollJob) nowSec() int64 {
	if j.now != nil {
		return j.now()
	}
	return time.Now().Unix()
}
