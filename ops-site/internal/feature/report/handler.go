package report

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// quotaPerUnit 与主站 common.QuotaPerUnit 一致：quota / 500000 = USD。
const quotaPerUnit = 500000.0

// Handler 持有按 station 取上游客户端的工厂 + 默认站 id。模块不持有 SK。
type Handler struct {
	upstream   func(stationID string) upstream.Upstream
	defaultSta string
}

// New 构造 report handler。defaultStation 为请求未带 station 时的回退站 id。
func New(up func(stationID string) upstream.Upstream, defaultStation string) *Handler {
	return &Handler{upstream: up, defaultSta: defaultStation}
}

// stationOf 取请求 station，缺省回退默认站。
func (h *Handler) stationOf(r *http.Request) string {
	if s := r.URL.Query().Get("station"); s != "" {
		return s
	}
	return h.defaultSta
}

// cutoffSec 由 hours 参数算【秒级】Unix 时间戳下界，默认 defHours。
// 铁律（契约§9）：logs.created_at 秒级；模板参数名 cutoff_ms 是历史误命名，
// 值必须按秒传，绝不用 UnixMilli。
func cutoffSec(r *http.Request, defHours int) int64 {
	hrs := defHours
	if v := r.URL.Query().Get("hours"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			hrs = n
		}
	}
	return time.Now().Add(-time.Duration(hrs) * time.Hour).Unix()
}

// ConsumeTopN GET /f/report/api/consume-top-n?station=&hours=&n=
func (h *Handler) ConsumeTopN(w http.ResponseWriter, r *http.Request) {
	n := 20
	if v := r.URL.Query().Get("n"); v != "" {
		if x, err := strconv.Atoi(v); err == nil && x > 0 {
			n = x
		}
	}
	res, err := h.upstream(h.stationOf(r)).SQLExec(r.Context(),
		"report.consume_by_user_top_n",
		map[string]any{"cutoff_ms": cutoffSec(r, 24), "n": n})
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, withCostUSD(res, "total_quota"))
}

// ByModel GET /f/report/api/by-model?station=&hours=&model=
func (h *Handler) ByModel(w http.ResponseWriter, r *http.Request) {
	res, err := h.upstream(h.stationOf(r)).SQLExec(r.Context(),
		"report.consume_by_model_daily",
		map[string]any{"cutoff_ms": cutoffSec(r, 24*7), "model_filter": r.URL.Query().Get("model")})
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, withCostUSD(res, "total_quota"))
}

// ByDept GET /f/report/api/by-dept?station=&hours=
func (h *Handler) ByDept(w http.ResponseWriter, r *http.Request) {
	res, err := h.upstream(h.stationOf(r)).SQLExec(r.Context(),
		"report.consume_by_dept_daily",
		map[string]any{"cutoff_ms": cutoffSec(r, 24*7)})
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, withCostUSD(res, "total_quota"))
}

// TokenDist GET /f/report/api/token-dist?station=
func (h *Handler) TokenDist(w http.ResponseWriter, r *http.Request) {
	res, err := h.upstream(h.stationOf(r)).SQLExec(r.Context(),
		"report.token_usage_distribution", map[string]any{})
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"columns": res.Columns, "rows": res.Rows})
}

// ErrorLogs GET /f/report/api/errors?station=&n= —— 报错大屏（走官方 GET /api/log/?type=5）。
func (h *Handler) ErrorLogs(w http.ResponseWriter, r *http.Request) {
	n := 100
	if v := r.URL.Query().Get("n"); v != "" {
		if x, err := strconv.Atoi(v); err == nil && x > 0 {
			n = x
		}
	}
	rows, err := h.upstream(h.stationOf(r)).ErrorLogList(r.Context(), 0, cutoffSec(r, 24), n)
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	// 保持通用表格 {columns, rows} 形态，列名与前端动态渲染兼容。
	cols := []string{"id", "created_at", "channel_id", "channel_name", "username", "model_name", "content", "other"}
	out := make([][]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, []any{r.ID, r.CreatedAt, r.ChannelID, r.ChannelName, r.Username, r.ModelName, r.Content, r.Other})
	}
	writeJSON(w, http.StatusOK, map[string]any{"columns": cols, "rows": out})
}

// withCostUSD 给结果每行追加 cost_usd（quotaCol 列 / 500000）。
func withCostUSD(res upstream.SQLResult, quotaCol string) map[string]any {
	qi := indexOf(res.Columns, quotaCol)
	out := make([]map[string]any, 0, len(res.Rows))
	for _, row := range res.Rows {
		m := rowToMap(res.Columns, row)
		if qi >= 0 && qi < len(row) {
			m["cost_usd"] = toFloat(row[qi]) / quotaPerUnit
		}
		out = append(out, m)
	}
	return map[string]any{"columns": res.Columns, "rows": out}
}

func indexOf(cols []string, name string) int {
	for i, c := range cols {
		if c == name {
			return i
		}
	}
	return -1
}

func rowToMap(cols []string, row []any) map[string]any {
	m := make(map[string]any, len(cols))
	for i, c := range cols {
		if i < len(row) {
			m[c] = row[i]
		}
	}
	return m
}

func toFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	case int:
		return float64(n)
	case []byte:
		f, _ := strconv.ParseFloat(string(n), 64)
		return f
	case string:
		f, _ := strconv.ParseFloat(n, 64)
		return f
	case json.Number:
		f, _ := n.Float64()
		return f
	}
	return 0
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// writeUpstreamErr 把 *UpstreamError 归一为 {error,code,station} JSON。
// 缺模板(template_missing) → 404；其余上游失败 → 502。
func writeUpstreamErr(w http.ResponseWriter, err error) {
	if ue, ok := err.(*upstream.UpstreamError); ok {
		status := http.StatusBadGateway
		if ue.Code == "template_missing" {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": ue.Msg, "code": ue.Code, "station": ue.Station})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
}
