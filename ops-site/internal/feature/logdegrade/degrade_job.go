package logdegrade

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// 错误日志走官方 GET /api/log/?type=5（type=5=LogTypeError），不再依赖 SQL 模板。
const (
	defaultCooldownSec  = 1800 // 命中后 30min 冷却，避免重复禁用/告警
	consecutiveLookback = 3600 // consecutive_fail 无时间窗，回看最近 1h 错误日志
	fetchLimit          = 1000 // 单次拉错误日志上限（模板 max=1000）
)

type nowFunc func() int64

// DegradeJob 周期评估：拉错误日志/失败率统计 → 规则评估 → 命中去重 → 处置(禁用/告警/记录) → 恢复扫描。
type DegradeJob struct {
	store       *Store
	upFactory   func(stationID string) upstream.Upstream
	stations    *station.Registry
	notify      notify.DingTalk
	now         nowFunc
	logger      *slog.Logger
	cooldownSec int64
}

// upFor 按规则站点取上游；StationID 空则取默认站。
func (j *DegradeJob) upFor(stationID string) upstream.Upstream {
	if stationID == "" && j.stations != nil {
		stationID = j.stations.Default().ID
	}
	if j.upFactory == nil {
		return nil
	}
	return j.upFactory(stationID)
}

// runOnce 跑一轮评估。故障隔离：单规则/单渠道失败不影响其余。按规则类型分流后统一做恢复扫描。
func (j *DegradeJob) runOnce(ctx context.Context) error {
	rules, err := j.store.ListEnabledRules(ctx)
	if err != nil {
		return err
	}
	now := j.nowSec()
	cooldown := j.cooldownSec
	if cooldown <= 0 {
		cooldown = defaultCooldownSec
	}

	for _, rule := range rules {
		up := j.upFor(rule.StationID)
		if up == nil {
			continue
		}
		if rule.Type == TypeFailureRate {
			j.evalFailureRate(ctx, up, rule, now, cooldown)
			continue
		}
		j.evalErrorLogRule(ctx, up, rule, now, cooldown) // 老三类：consecutive/window/code_regex_window
	}
	j.recoverScan(ctx, now)
	return nil
}

// evalErrorLogRule 处理老三类规则（consecutive_fail/window_fail_count/code_regex_window）：
// 拉错误日志 → 按渠道分组 → 评估 → 冷却去重 → 处置。
func (j *DegradeJob) evalErrorLogRule(ctx context.Context, up upstream.Upstream, rule Rule, now, cooldown int64) {
	cutoff, windowStart := j.cutoffFor(rule, now)
	logs, err := FetchErrorLogs(ctx, up, cutoff, rule.ChannelID)
	if err != nil {
		if j.logger != nil {
			j.logger.Warn("logdegrade fetch logs failed", "rule", rule.Name, "err", err)
		}
		return
	}
	for _, ch := range distinctChannels(logs, rule.ChannelID) {
		chLogs := FilterByChannel(logs, ch)
		hit, err := j.evaluate(rule, ch, chLogs, windowStart)
		if err != nil {
			if j.logger != nil {
				j.logger.Warn("logdegrade evaluate failed", "rule", rule.Name, "channel", ch, "err", err)
			}
			continue
		}
		if hit == nil {
			continue
		}
		if has, _ := j.store.HasRecentEvent(ctx, rule.ID, rule.StationID, ch, now-cooldown); has {
			continue // 冷却期内已处置，跳过
		}
		j.handleHit(ctx, rule.StationID, *hit, now)
	}
}

// evalFailureRate 对规则白名单渠道逐个取窗口 stat 评估失败率。
func (j *DegradeJob) evalFailureRate(ctx context.Context, up upstream.Upstream, rule Rule, now, cooldown int64) {
	for _, ch := range rule.ChannelIDList() {
		sample, err := j.sampleFor(ctx, up, rule, ch, now)
		if err != nil {
			if j.logger != nil {
				j.logger.Warn("logdegrade stat failed", "rule", rule.Name, "channel", ch, "err", err)
			}
			continue
		}
		hit, err := EvaluateFailureRate(rule, rule.StationID, ch, sample)
		if err != nil || hit == nil {
			continue
		}
		if has, _ := j.store.HasRecentEvent(ctx, rule.ID, rule.StationID, ch, now-cooldown); has {
			continue
		}
		j.handleHit(ctx, rule.StationID, *hit, now)
		// 命中即登记降级状态，供恢复扫描跟踪。
		_ = j.store.UpsertState(ctx, DegradeState{RuleID: rule.ID, StationID: rule.StationID,
			ChannelID: ch, State: "degraded", HealthyWindows: 0, DegradedAt: now, UpdatedAt: now})
	}
}

// sampleFor 调 LogStat 组装失败率快照（窗口 = [now-WindowSec, now]）。
func (j *DegradeJob) sampleFor(ctx context.Context, up upstream.Upstream, rule Rule, channelID, now int64) (FailureRateSample, error) {
	stat, err := up.LogStat(ctx, upstream.LogFilter{
		ChannelID: int(channelID),
		StartSec:  now - int64(rule.WindowSec),
		EndSec:    now,
	})
	if err != nil {
		return FailureRateSample{}, err
	}
	return FailureRateSample{Total: stat.Total, Failed: stat.FailedCount, ErrorCodes: stat.ErrorCodes}, nil
}

// recoverScan 遍历降级状态，复查失败率；连续 RecoverWindows 窗健康则恢复渠道。
func (j *DegradeJob) recoverScan(ctx context.Context, now int64) {
	states, err := j.store.ListStates(ctx)
	if err != nil {
		return
	}
	for _, st := range states {
		rule, err := j.store.GetRule(ctx, st.RuleID)
		if err != nil || !rule.RecoverEnabled {
			continue
		}
		up := j.upFor(st.StationID)
		if up == nil {
			continue
		}
		sample, err := j.sampleFor(ctx, up, rule, st.ChannelID, now)
		if err != nil {
			continue
		}
		hit, _ := EvaluateFailureRate(rule, st.StationID, st.ChannelID, sample)
		if hit != nil {
			// 仍不健康：健康计数归零
			st.HealthyWindows = 0
			st.State = "degraded"
			st.UpdatedAt = now
			_ = j.store.UpsertState(ctx, st)
			continue
		}
		st.HealthyWindows++
		st.State = "recovering"
		st.UpdatedAt = now
		if st.HealthyWindows >= rule.RecoverWindows {
			if err := up.EnableChannel(ctx, int(st.ChannelID)); err != nil {
				if j.logger != nil {
					j.logger.Warn("logdegrade enable channel failed", "channel", st.ChannelID, "err", err)
				}
				continue
			}
			_, _ = j.store.InsertEvent(ctx, Event{RuleID: rule.ID, RuleName: rule.Name,
				StationID: st.StationID, ChannelID: st.ChannelID, Action: "enable",
				Kind: EventKindRecover, CreatedAt: now})
			_ = j.store.DeleteState(ctx, st.RuleID, st.StationID, st.ChannelID)
			continue
		}
		_ = j.store.UpsertState(ctx, st)
	}
}

// cutoffFor 返回拉日志的 cutoff 秒级；windowStart 仅 window 规则有意义。
func (j *DegradeJob) cutoffFor(rule Rule, now int64) (cutoff, windowStart int64) {
	switch rule.Type {
	case TypeWindowFailCount, TypeCodeRegexWindow:
		if rule.WindowSec > 0 {
			ws := now - int64(rule.WindowSec)
			return ws, ws
		}
	}
	return now - consecutiveLookback, 0
}

// evaluate 按规则类型分流：consecutive/window 走 Probe 转换；code_regex_window 直接吃 ErrorLog。
func (j *DegradeJob) evaluate(rule Rule, ch int64, chLogs []ErrorLog, windowStart int64) (*RuleHit, error) {
	switch rule.Type {
	case TypeConsecutiveFail:
		return EvaluateConsecutiveFail(rule, ch, ErrorLogsToProbes(chLogs))
	case TypeWindowFailCount:
		return EvaluateWindowFailCount(rule, ch, ErrorLogsToProbes(chLogs), windowStart)
	case TypeCodeRegexWindow:
		return EvaluateCodeRegexWindow(rule, ch, chLogs)
	default:
		return nil, fmt.Errorf("unknown rule type: %s", rule.Type)
	}
}

// handleHit 处置命中：先写 event(审计优先)，再按 action 禁用/告警。
func (j *DegradeJob) handleHit(ctx context.Context, stationID string, hit RuleHit, now int64) {
	detail, _ := json.Marshal(map[string]any{
		"probe_ids": hit.ProbeIDs, "window_start": hit.WindowStart,
	})
	if _, err := j.store.InsertEvent(ctx, Event{
		RuleID: hit.RuleID, RuleName: hit.RuleName, StationID: stationID, ChannelID: hit.ChannelID,
		Action: hit.Action, Kind: EventKindDegrade, Threshold: hit.Threshold, ActualValue: hit.ActualValue,
		DetailJSON: string(detail), CreatedAt: now,
	}); err != nil {
		if j.logger != nil {
			j.logger.Error("logdegrade insert event failed", "rule", hit.RuleName, "err", err)
		}
		return // 审计失败则不继续处置（audit-first）
	}

	if hit.Action == ActionDisable || hit.Action == ActionDisableNotify {
		if up := j.upFor(stationID); up != nil {
			if err := up.DisableChannel(ctx, int(hit.ChannelID)); err != nil && j.logger != nil {
				j.logger.Warn("logdegrade disable channel failed", "channel", hit.ChannelID, "err", err)
			}
		}
	}
	if hit.Action != ActionNoop && j.notify != nil {
		md := alert.DegradeMarkdown(hit.RuleName, hit.ChannelID, hit.Action, hit.ActualValue)
		if err := j.notify.Send(ctx, md); err != nil && j.logger != nil {
			j.logger.Warn("logdegrade alert send failed", "channel", hit.ChannelID, "err", err)
		}
	}
}

// FetchErrorLogs 是 job 与 handler dry-run 共用的错误日志拉取+解析（走官方 GET /api/log/?type=5）。
func FetchErrorLogs(ctx context.Context, up upstream.Upstream, cutoff, channelID int64) ([]ErrorLog, error) {
	rows, err := up.ErrorLogList(ctx, int(channelID), cutoff, fetchLimit)
	if err != nil {
		return nil, err
	}
	out := make([]ErrorLog, 0, len(rows))
	for _, r := range rows {
		out = append(out, ErrorLog{
			ID:         r.ID,
			CreatedAt:  r.CreatedAt,
			ChannelID:  r.ChannelID,
			Model:      r.ModelName,
			Content:    r.Content,
			StatusCode: parseStatusFromOther(r.Other),
		})
	}
	return out, nil
}

// parseStatusFromOther 从 logs.other 的 JSON 文本里解析 status_code（Go 端解析，DB 零 JSON 函数）。
// 缺列/空串/非法 JSON 均返回 0，向后兼容无 other 列的旧模板。
func parseStatusFromOther(otherJSON string) int {
	if otherJSON == "" {
		return 0
	}
	var m struct {
		StatusCode int `json:"status_code"`
	}
	if err := json.Unmarshal([]byte(otherJSON), &m); err != nil {
		return 0
	}
	return m.StatusCode
}

func (j *DegradeJob) nowSec() int64 {
	if j.now != nil {
		return j.now()
	}
	return time.Now().Unix()
}
