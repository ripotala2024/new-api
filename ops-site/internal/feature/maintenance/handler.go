package maintenance

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

const confirmWord = "PURGE"

// Handler 持有按 station 取上游客户端的工厂 + 默认站 id。
type Handler struct {
	upstream   func(stationID string) upstream.Upstream
	defaultSta string
}

// New 构造 maintenance handler。
func New(up func(stationID string) upstream.Upstream, defaultStation string) *Handler {
	return &Handler{upstream: up, defaultSta: defaultStation}
}

func (h *Handler) stationOf(r *http.Request) string {
	if s := r.URL.Query().Get("station"); s != "" {
		return s
	}
	return h.defaultSta
}

// guard 校验确认词与保留天数；返回 days, ok。守门必须在任何上游调用前完成。
func guard(w http.ResponseWriter, r *http.Request) (int, bool) {
	if r.URL.Query().Get("confirm") != confirmWord {
		writeJSON(w, http.StatusBadRequest,
			map[string]any{"error": "缺少确认词 confirm=PURGE，破坏性操作已拒绝"})
		return 0, false
	}
	days, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil || days < 1 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "days 必须为正整数（保留天数）"})
		return 0, false
	}
	return days, true
}

// PurgeLogs POST /f/maintenance/api/purge-logs?station=&days=&confirm=PURGE
// 删除 N 天前 logs。cutoff_ms 是历史误名（契约§9），传【秒级】Unix，毫秒级会误删全部日志。
func (h *Handler) PurgeLogs(w http.ResponseWriter, r *http.Request) {
	days, ok := guard(w, r)
	if !ok {
		return
	}
	cutoff := time.Now().AddDate(0, 0, -days).Unix() // 秒级
	res, err := h.upstream(h.stationOf(r)).SQLExec(r.Context(),
		"maintenance.purge_old_logs", map[string]any{"cutoff_ms": cutoff})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

// PurgeQuota POST /f/maintenance/api/purge-quota?station=&days=&confirm=PURGE
// 删除 N 天前 quota_data。参数名 cutoff（秒级 Unix）。
func (h *Handler) PurgeQuota(w http.ResponseWriter, r *http.Request) {
	days, ok := guard(w, r)
	if !ok {
		return
	}
	cutoff := int(time.Now().AddDate(0, 0, -days).Unix()) // 秒级
	res, err := h.upstream(h.stationOf(r)).SQLExec(r.Context(),
		"maintenance.purge_old_quota_data", map[string]any{"cutoff": cutoff})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	if ue, ok := err.(*upstream.UpstreamError); ok {
		writeJSON(w, http.StatusBadGateway,
			map[string]any{"error": ue.Msg, "code": ue.Code, "station": ue.Station})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
}
