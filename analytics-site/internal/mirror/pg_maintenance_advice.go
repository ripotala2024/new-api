package mirror

import (
	"encoding/json"
	"math"
	"strconv"
	"time"
)

type pgMaintenanceAdviceItem struct {
	State  string `json:"state"`
	Reason string `json:"reason"`
}
type pgMaintenanceAdvice struct {
	Vacuum  pgMaintenanceAdviceItem `json:"vacuum"`
	Analyze pgMaintenanceAdviceItem `json:"analyze"`
}

// 仅根据 PG 统计估算筛选手工维护候选，不做业务表扫描，也不判断执行计划。
func assessPGMaintenance(logs, settings pgHealthSection, now time.Time, previousAnalyze *pgMaintenanceRecord) pgMaintenanceAdvice {
	unknown := pgMaintenanceAdviceItem{"unknown", "检测未完成或统计不可用，请刷新并核对 PG。"}
	out := pgMaintenanceAdvice{Vacuum: unknown, Analyze: unknown}
	var l *struct {
		Rows            *float64          `json:"estimated_rows"`
		Dead            *int64            `json:"dead_rows"`
		Visible         *float64          `json:"visible_pct"`
		Modified        *int64            `json:"modified_since_analyze"`
		HasRequestID    bool              `json:"request_id_exists"`
		HasStats        *bool             `json:"request_id_stats"`
		LastVacuum      int64             `json:"last_vacuum"`
		LastAutovacuum  int64             `json:"last_autovacuum"`
		LastAnalyze     int64             `json:"last_analyze"`
		LastAutoanalyze int64             `json:"last_autoanalyze"`
		Options         map[string]string `json:"autovacuum_options"`
	}
	if !logs.OK || json.Unmarshal(logs.Data, &l) != nil || l == nil {
		return out
	}
	var global []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	params := map[string]string{}
	if settings.OK && json.Unmarshal(settings.Data, &global) == nil {
		for _, p := range global {
			params[p.Name] = p.Value
		}
	}
	read := func(key string) (float64, bool) {
		raw, ok := l.Options[key]
		if !ok {
			raw = params[key]
		}
		n, e := strconv.ParseFloat(raw, 64)
		return n, e == nil && !math.IsInf(n, 0) && !math.IsNaN(n)
	}
	threshold := func(action string) (float64, bool) {
		prefix := "autovacuum_" + action + "_"
		base, bok := read(prefix + "threshold")
		scale, sok := read(prefix + "scale_factor")
		if !bok || !sok || base < 0 || scale < 0 || l.Rows == nil || *l.Rows < 0 {
			return 0, false
		}
		value := base + scale*(*l.Rows)
		if action == "vacuum" {
			if cap, ok := read(prefix + "max_threshold"); ok && cap >= 0 {
				value = min(value, cap)
			}
		}
		return value, !math.IsInf(value, 0)
	}
	if l.Dead != nil && *l.Dead >= 0 {
		limit, known := threshold("vacuum")
		last := max(l.LastVacuum, l.LastAutovacuum)
		switch {
		case *l.Dead == 0 || known && float64(*l.Dead) <= limit:
			out.Vacuum = pgMaintenanceAdviceItem{"not_needed", "死元组为零或未超过常规清理阈值；不建议停服手工 VACUUM。"}
		case l.Visible != nil && *l.Visible >= 90 && last > 0 && now.Unix() >= last && now.Unix()-last < 300:
			out.Vacuum = pgMaintenanceAdviceItem{"not_needed", "最近 5 分钟已有清理且可见页比例较高，等待统计更新后再评估。"}
		case known:
			out.Vacuum = pgMaintenanceAdviceItem{"recommended", "死元组估计已超过常规清理阈值；如自动清理没有及时跟上，可安排手工 VACUUM。"}
		}
	}
	if !l.HasRequestID {
		out.Analyze = pgMaintenanceAdviceItem{"unknown", "未确认 request_id 列存在，不能执行定向 ANALYZE。"}
	} else if l.Rows != nil && *l.Rows == 0 && l.Modified != nil && *l.Modified == 0 {
		out.Analyze = pgMaintenanceAdviceItem{"not_needed", "表估计为空且无变更，不需要定向 ANALYZE。"}
	} else if l.HasStats != nil {
		limit, known := threshold("analyze")
		modified := l.Modified
		// 定向 ANALYZE 不一定清零整表的修改计数。若统计尚未被后续
		// ANALYZE 更新，用上次维护采样为基线，避免把旧变更反复计入。
		if previousAnalyze != nil && modified != nil && previousAnalyze.Finished > 0 && max(l.LastAnalyze, l.LastAutoanalyze) <= previousAnalyze.Finished {
			var before struct {
				Modified *int64 `json:"modified_since_analyze"`
			}
			raw := previousAnalyze.After
			if len(raw) == 0 {
				raw = previousAnalyze.Before
			}
			if json.Unmarshal(raw, &before) == nil && before.Modified != nil && *before.Modified >= 0 && *modified >= *before.Modified {
				delta := *modified - *before.Modified
				modified = &delta
			}
		}
		last := max(l.LastAnalyze, l.LastAutoanalyze)
		switch {
		case !*l.HasStats:
			out.Analyze = pgMaintenanceAdviceItem{"recommended", "PG 未记录 request_id 列统计，可在停服确认后执行定向 ANALYZE。"}
		case modified != nil && (*modified == 0 || known && *modified > 0 && float64(*modified) <= limit):
			out.Analyze = pgMaintenanceAdviceItem{"not_needed", "request_id 列统计存在，且修改量未超过自动分析阈值。"}
		case last > 0 && now.Unix() >= last && now.Unix()-last < 300:
			out.Analyze = pgMaintenanceAdviceItem{"not_needed", "最近 5 分钟已分析且列统计存在，等待统计更新后再评估。"}
		case modified != nil && known && float64(*modified) > limit:
			out.Analyze = pgMaintenanceAdviceItem{"recommended", "上次分析后的修改量已超过自动分析阈值，且本次需要更新 request_id 统计时可执行。"}
		}
	}
	return out
}

func (a pgMaintenanceAdvice) mayRun(action string) string {
	commands := pgMaintenanceCommands(action)
	if len(commands) == 0 {
		return "INVALID_PG_MAINTENANCE_REQUEST"
	}
	for _, phase := range commands {
		item := a.Vacuum
		if phase == "analyze" {
			item = a.Analyze
		}
		switch item.State {
		case "not_needed":
			return "PG_MAINTENANCE_NOT_NEEDED"
		case "recommended":
		default:
			return "PG_MAINTENANCE_ASSESSMENT_UNAVAILABLE"
		}
	}
	return ""
}

func lastConfirmedPGAnalyze(records []pgMaintenanceRecord, sourceID string) *pgMaintenanceRecord {
	for _, r := range records {
		if r.SourceIdentity == sourceID && r.AnalyzeComplete && r.Finished > 0 {
			return &r
		}
	}
	return nil
}
