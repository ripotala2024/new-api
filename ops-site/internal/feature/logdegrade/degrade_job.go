package logdegrade

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// 拉错误日志的 SQL 模板名（P3 Task0 已为其加 channel_id 过滤）。
const errorLogsTemplate = "report.error_logs_recent"

const (
	defaultCooldownSec  = 1800 // 命中后 30min 冷却，避免重复禁用/告警
	consecutiveLookback = 3600 // consecutive_fail 无时间窗，回看最近 1h 错误日志
	fetchLimit          = 1000 // 单次拉错误日志上限（模板 max=1000）
)

type nowFunc func() int64

// DegradeJob 周期评估：拉错误日志 → 规则评估 → 命中去重 → 处置(禁用/告警/记录)。
type DegradeJob struct {
	store       *Store
	up          upstream.Upstream
	notify      notify.DingTalk
	now         nowFunc
	logger      *slog.Logger
	cooldownSec int64
}

// runOnce 跑一轮评估。故障隔离：单规则/单渠道失败不影响其余。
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
		cutoff, windowStart := j.cutoffFor(rule, now)
		logs, err := j.fetchErrorLogs(ctx, cutoff, rule.ChannelID)
		if err != nil {
			if j.logger != nil {
				j.logger.Warn("logdegrade fetch logs failed", "rule", rule.Name, "err", err)
			}
			continue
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
			if has, _ := j.store.HasRecentEvent(ctx, rule.ID, ch, now-cooldown); has {
				continue // 冷却期内已处置，跳过
			}
			j.handleHit(ctx, *hit, now)
		}
	}
	return nil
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
func (j *DegradeJob) handleHit(ctx context.Context, hit RuleHit, now int64) {
	detail, _ := json.Marshal(map[string]any{
		"probe_ids": hit.ProbeIDs, "window_start": hit.WindowStart,
	})
	if _, err := j.store.InsertEvent(ctx, Event{
		RuleID: hit.RuleID, RuleName: hit.RuleName, ChannelID: hit.ChannelID, Action: hit.Action,
		Threshold: hit.Threshold, ActualValue: hit.ActualValue, DetailJSON: string(detail), CreatedAt: now,
	}); err != nil {
		if j.logger != nil {
			j.logger.Error("logdegrade insert event failed", "rule", hit.RuleName, "err", err)
		}
		return // 审计失败则不继续处置（audit-first）
	}

	if (hit.Action == ActionDisable || hit.Action == ActionDisableNotify) && j.up != nil {
		if err := j.up.DisableChannel(ctx, int(hit.ChannelID)); err != nil && j.logger != nil {
			j.logger.Warn("logdegrade disable channel failed", "channel", hit.ChannelID, "err", err)
		}
	}
	if hit.Action != ActionNoop && j.notify != nil {
		md := alert.DegradeMarkdown(hit.RuleName, hit.ChannelID, hit.Action, hit.ActualValue)
		if err := j.notify.Send(ctx, md); err != nil && j.logger != nil {
			j.logger.Warn("logdegrade alert send failed", "channel", hit.ChannelID, "err", err)
		}
	}
}

// fetchErrorLogs 经 SQLExec 拉错误日志并解析为 []ErrorLog（保持模板的 created_at DESC 倒序）。
func (j *DegradeJob) fetchErrorLogs(ctx context.Context, cutoff, channelID int64) ([]ErrorLog, error) {
	return FetchErrorLogs(ctx, j.up, cutoff, channelID)
}

// FetchErrorLogs 是 job 与 handler dry-run 共用的错误日志拉取+解析（经 SQLExec 模板）。
func FetchErrorLogs(ctx context.Context, up upstream.Upstream, cutoff, channelID int64) ([]ErrorLog, error) {
	res, err := up.SQLExec(ctx, errorLogsTemplate, map[string]any{
		"cutoff_sec": cutoff, "channel_id": int(channelID), "n": fetchLimit,
	})
	if err != nil {
		return nil, err
	}
	idx := columnIndex(res.Columns)
	out := make([]ErrorLog, 0, len(res.Rows))
	for _, row := range res.Rows {
		out = append(out, ErrorLog{
			ID:         toInt64(at(row, idx["id"])),
			CreatedAt:  toInt64(at(row, idx["created_at"])),
			ChannelID:  toInt64(at(row, idx["channel_id"])),
			Model:      toStr(at(row, idx["model_name"])),
			Content:    toStr(at(row, idx["content"])),
			StatusCode: parseStatusFromOther(toStr(at(row, idx["other"]))),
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
