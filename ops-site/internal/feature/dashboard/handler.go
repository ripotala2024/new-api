package dashboard

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// Handler dashboard 前台 API：当前健康(live 聚合) + 历史趋势(快照列表) + v2 多维分析。
type Handler struct {
	store     *Store
	up        upstream.Upstream
	windowSec int
	now       func() int64

	// v2 多维分析按 station 取上游（支持过滤栏站点切换）；defaultSta 为缺省站。
	upstreamOf func(stationID string) upstream.Upstream
	defaultSta string
}

// NewHandler 构造 handler。up 可为 nil（无上游时 live 接口返回 503，trend 仍可读历史）。
func NewHandler(store *Store, up upstream.Upstream, windowSec int, now func() int64) *Handler {
	return &Handler{store: store, up: up, windowSec: windowSec, now: now}
}

// WithStations 注入 v2 多维分析所需的按 station 取上游工厂 + 缺省站 id。
func (h *Handler) WithStations(upstreamOf func(stationID string) upstream.Upstream, defaultStation string) *Handler {
	h.upstreamOf = upstreamOf
	h.defaultSta = defaultStation
	return h
}

func (h *Handler) nowSec() int64 {
	if h.now != nil {
		return h.now()
	}
	return nowSecDefault()
}

// Current GET /f/dashboard/api/current → 实时聚合一份当前健康快照（不落库）。
func (h *Handler) Current(w http.ResponseWriter, r *http.Request) {
	if h.up == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "上游不可用", "code": "no_upstream"})
		return
	}
	snap, err := Aggregate(r.Context(), h.up, h.windowSec, h.nowSec())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "upstream_error"})
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

// Latest GET /f/dashboard/api/latest → 最近一条已落库快照（无则 204）。
func (h *Handler) Latest(w http.ResponseWriter, r *http.Request) {
	snap, err := h.store.LatestSnapshot(r.Context())
	if errors.Is(err, sql.ErrNoRows) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

// Trend GET /f/dashboard/api/trend?limit=100 → 历史快照(时间升序)。
func (h *Handler) Trend(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	snaps, err := h.store.ListSnapshots(r.Context(), limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"snapshots": snaps})
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg, "code": "dashboard_error"})
}
