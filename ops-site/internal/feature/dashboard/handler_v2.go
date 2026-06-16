package dashboard

import (
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// v2 多维分析端点。station 切换用 upstreamOf 工厂；range 关键字解析见 parseRange。

// stationUpstream 取请求 station 对应上游（缺省回退 defaultSta）。
// 未注入工厂或取不到上游时返回 nil，调用方据此回 503。
func (h *Handler) stationUpstream(r *http.Request) upstream.Upstream {
	if h.upstreamOf == nil {
		return nil
	}
	sta := r.URL.Query().Get("station")
	if sta == "" {
		sta = h.defaultSta
	}
	return h.upstreamOf(sta)
}

// rangeKey 取 range 查询参数，缺省 today。
func rangeKey(r *http.Request) string {
	if v := r.URL.Query().Get("range"); v != "" {
		return v
	}
	return "today"
}

// userIDParam 取 user_id 查询参数，缺省 0（不过滤）。
func userIDParam(r *http.Request) int64 {
	if v := r.URL.Query().Get("user_id"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

// nParam 取 n 查询参数，缺省 def，限制上界 max。
func nParam(r *http.Request, def, max int) int {
	n := def
	if v := r.URL.Query().Get("n"); v != "" {
		if x, err := strconv.Atoi(v); err == nil && x > 0 {
			n = x
		}
	}
	if n > max {
		n = max
	}
	return n
}

// KPIHandler GET /api/kpi?station=&range=today|7d|30d&user_id= → 概览 KPI + 环比。
func (h *Handler) KPIHandler(w http.ResponseWriter, r *http.Request) {
	up := h.stationUpstream(r)
	if up == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "上游不可用", "code": "no_upstream"})
		return
	}
	tr := parseRange(rangeKey(r), h.nowSec())
	res, err := KPI(r.Context(), up, tr, userIDParam(r))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "upstream_error"})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// RankHandler GET /api/rank?station=&dim=channel|user|token|model&range=&user_id=&n= → 维度排行。
func (h *Handler) RankHandler(w http.ResponseWriter, r *http.Request) {
	up := h.stationUpstream(r)
	if up == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "上游不可用", "code": "no_upstream"})
		return
	}
	tr := parseRange(rangeKey(r), h.nowSec())
	rows, dim, err := Rank(r.Context(), up, r.URL.Query().Get("dim"), tr, userIDParam(r), nParam(r, 50, 100))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "upstream_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dim": dim, "rows": rows})
}

// SeriesHandler GET /api/series?station=&range=&user_id= → 按天时间趋势。
func (h *Handler) SeriesHandler(w http.ResponseWriter, r *http.Request) {
	up := h.stationUpstream(r)
	if up == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "上游不可用", "code": "no_upstream"})
		return
	}
	tr := parseRange(rangeKey(r), h.nowSec())
	pts, err := Series(r.Context(), up, tr, userIDParam(r))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "upstream_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"points": pts})
}

// UsersHandler GET /api/users?station=&range= → 过滤栏用户下拉。
func (h *Handler) UsersHandler(w http.ResponseWriter, r *http.Request) {
	up := h.stationUpstream(r)
	if up == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "上游不可用", "code": "no_upstream"})
		return
	}
	tr := parseRange(rangeKey(r), h.nowSec())
	users, err := Users(r.Context(), up, tr, nParam(r, 200, 1000))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "upstream_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}
