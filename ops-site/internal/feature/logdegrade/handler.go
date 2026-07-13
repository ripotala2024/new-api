package logdegrade

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

// Handler 降级规则前台 API：规则 CRUD + 事件列表 + 规则解释/dry-run。
type Handler struct {
	store *Store
	// dryRunFetch 拉当前错误日志做 dry-run 预览（可为 nil → 仅返回解释，不预览）。
	dryRunFetch fetchFunc
	now         nowFunc
}

// fetchFunc 拉错误日志的函数签名（feature.go 注入真实 upstream 适配，测试可替换）。
type fetchFunc func(ctx context.Context, cutoff, channelID int64) ([]ErrorLog, error)

// NewHandler 构造 handler。dryRunFetch 可为 nil。
func NewHandler(store *Store, dryRunFetch fetchFunc, now nowFunc) *Handler {
	return &Handler{store: store, dryRunFetch: dryRunFetch, now: now}
}

func (h *Handler) nowSec() int64 {
	if h.now != nil {
		return h.now()
	}
	return nowSecDefault()
}

type ruleReq struct {
	Name         string `json:"name"`
	Type         string `json:"type"`
	ChannelID    int64  `json:"channel_id"`
	FailCount    int    `json:"fail_count"`
	WindowSec    int    `json:"window_sec"`
	WindowCount  int    `json:"window_count"`
	Action       string `json:"action"`
	Enabled      bool   `json:"enabled"`
	StatusCodes  string `json:"status_codes"`
	MessageRegex string `json:"message_regex"`
	Priority     int    `json:"priority"`

	// 实时失败率 + 站点白名单增强字段（failure_rate 用）。
	StationID      string  `json:"station_id"`
	ChannelIDs     []int64 `json:"channel_ids"`
	MinSamples     int     `json:"min_samples"`
	FailRatePct    float64 `json:"fail_rate_pct"`
	RecoverEnabled bool    `json:"recover_enabled"`
	RecoverWindows int     `json:"recover_windows"`
}

func (r ruleReq) toRule(id int64) Rule {
	ids := make([]string, 0, len(r.ChannelIDs))
	for _, c := range r.ChannelIDs {
		ids = append(ids, strconv.FormatInt(c, 10))
	}
	return Rule{
		ID: id, Name: r.Name, Type: r.Type, ChannelID: r.ChannelID,
		FailCount: r.FailCount, WindowSec: r.WindowSec, WindowCount: r.WindowCount,
		Action: r.Action, Enabled: r.Enabled,
		StatusCodes: r.StatusCodes, MessageRegex: r.MessageRegex, Priority: r.Priority,
		StationID: r.StationID, ChannelIDs: strings.Join(ids, ","),
		MinSamples: r.MinSamples, FailRateBp: int(r.FailRatePct*100 + 0.5),
		RecoverEnabled: r.RecoverEnabled, RecoverWindows: r.RecoverWindows,
	}
}

// ruleView 是规则列表视图（含 explain 文案）。
type ruleView struct {
	Rule
	Explain string `json:"explain"`
}

// ListRules GET /f/logdegrade/api/rules
func (h *Handler) ListRules(w http.ResponseWriter, r *http.Request) {
	rules, err := h.store.ListAllRules(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	views := make([]ruleView, 0, len(rules))
	for _, ru := range rules {
		views = append(views, ruleView{Rule: ru, Explain: ExplainRule(ru)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": views})
}

// CreateRule POST /f/logdegrade/api/rules
func (h *Handler) CreateRule(w http.ResponseWriter, r *http.Request) {
	var req ruleReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	rule := req.toRule(0)
	if err := ValidateRule(rule); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "invalid_rule"})
		return
	}
	id, err := h.store.CreateRule(r.Context(), rule)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id})
}

// UpdateRule PUT /f/logdegrade/api/rules/{id}
func (h *Handler) UpdateRule(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var req ruleReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	rule := req.toRule(id)
	if err := ValidateRule(rule); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "invalid_rule"})
		return
	}
	if _, err := h.store.GetRule(r.Context(), id); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	rule.CreatedAt = 0 // UpdateRule 不改 created_at
	if err := h.store.UpdateRule(r.Context(), rule); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// DeleteRule DELETE /f/logdegrade/api/rules/{id}
func (h *Handler) DeleteRule(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.store.DeleteRule(r.Context(), id); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ListEvents GET /f/logdegrade/api/events?limit=100
func (h *Handler) ListEvents(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	events, err := h.store.ListEvents(r.Context(), limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

// Explain POST /f/logdegrade/api/explain
// body 为规则草稿，返回中文解释 + dry-run 预览（按当前错误日志评估会命中哪些渠道，不实际处置）。
func (h *Handler) Explain(w http.ResponseWriter, r *http.Request) {
	var req ruleReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	rule := req.toRule(0)
	resp := map[string]any{"explain": ExplainRule(rule)}
	if err := ValidateRule(rule); err != nil {
		resp["valid"] = false
		resp["validation_error"] = err.Error()
		writeJSON(w, http.StatusOK, resp)
		return
	}
	resp["valid"] = true

	if h.dryRunFetch != nil && rule.Type != TypeFailureRate {
		now := h.nowSec()
		var cutoff, windowStart int64
		switch rule.Type {
		case TypeWindowFailCount, TypeCodeRegexWindow:
			cutoff = now - int64(rule.WindowSec)
			windowStart = cutoff
		default:
			cutoff = now - consecutiveLookback
		}
		logs, err := h.dryRunFetch(r.Context(), cutoff, rule.ChannelID)
		if err == nil {
			var hitChannels []int64
			for _, ch := range distinctChannels(logs, rule.ChannelID) {
				chLogs := FilterByChannel(logs, ch)
				var hit *RuleHit
				switch rule.Type {
				case TypeConsecutiveFail:
					hit, _ = EvaluateConsecutiveFail(rule, ch, ErrorLogsToProbes(chLogs))
				case TypeCodeRegexWindow:
					hit, _ = EvaluateCodeRegexWindow(rule, ch, chLogs)
				default:
					hit, _ = EvaluateWindowFailCount(rule, ch, ErrorLogsToProbes(chLogs), windowStart)
				}
				if hit != nil {
					hitChannels = append(hitChannels, ch)
				}
			}
			resp["dry_run"] = map[string]any{
				"sampled_logs": len(logs),
				"hit_channels": hitChannels,
				"would_hit":    len(hitChannels) > 0,
			}
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// ---- helpers ----

func pathID(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PathValue("id"), 10, 64)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]any{"error": err.Error(), "code": "logdegrade_error"})
}
