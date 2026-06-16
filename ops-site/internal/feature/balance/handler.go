package balance

import (
	"encoding/json"
	"net/http"
	"strconv"
)

// Handler 余额监控前台 API（只读本地库 + target CRUD + 测试连接）。
type Handler struct {
	store   *Store
	queryFn queryFunc
}

// NewHandler 构造 handler。
func NewHandler(store *Store, queryFn queryFunc) *Handler {
	return &Handler{store: store, queryFn: queryFn}
}

// TargetView 是列表行视图。
type TargetView struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	BaseURL     string    `json:"base_url"`
	Threshold   float64   `json:"threshold"`
	Enabled     bool      `json:"enabled"`
	Balance     *float64  `json:"balance"`      // 最近成功余额；nil=无数据
	State       string    `json:"state"`        // ok/below/unknown
	TodayConsumed float64 `json:"today_consumed"`
	Trend       []float64 `json:"trend"`        // 近 7 次成功余额
	LastChecked int64     `json:"last_checked"` // 最近采集秒级 unix
}

// List GET /f/balance/api/targets
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	targets, err := h.store.ListAllTargets(ctx)
	if err != nil {
		writeBalErr(w, http.StatusInternalServerError, err)
		return
	}
	today := dayString(nowSec())
	views := make([]TargetView, 0, len(targets))
	for _, t := range targets {
		v := TargetView{ID: t.ID, Name: t.Name, BaseURL: t.BaseURL, Threshold: t.Threshold, Enabled: t.Enabled, State: "unknown"}
		if last, ok, _ := h.store.LastSuccess(ctx, t.ID); ok {
			b := last.Balance
			v.Balance = &b
			v.State = StateOf(b, t.Threshold)
			v.LastChecked = last.CheckedAt
		}
		// 今日消耗：优先 balance_daily 当日行
		if rows, _ := h.store.DailySince(ctx, t.ID, today); len(rows) > 0 {
			v.TodayConsumed = rows[len(rows)-1].Consumed
		}
		// 近 7 次趋势
		if pts, _ := h.store.HistorySince(ctx, t.ID, 0); len(pts) > 0 {
			start := 0
			if len(pts) > 7 {
				start = len(pts) - 7
			}
			for _, p := range pts[start:] {
				v.Trend = append(v.Trend, p.Balance)
			}
		}
		views = append(views, v)
	}
	writeJSONBal(w, http.StatusOK, map[string]any{"targets": views})
}

type targetReq struct {
	Name      string  `json:"name"`
	BaseURL   string  `json:"base_url"`
	SK        string  `json:"sk"`
	Threshold float64 `json:"threshold"`
	Enabled   bool    `json:"enabled"`
}

// Create POST /f/balance/api/targets
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	var req targetReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeBalErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Name == "" || req.BaseURL == "" {
		writeJSONBal(w, http.StatusBadRequest, map[string]any{"error": "name 与 base_url 必填", "code": "invalid_param"})
		return
	}
	id, err := h.store.CreateTarget(r.Context(), Target{
		Name: req.Name, BaseURL: req.BaseURL, SK: req.SK, Threshold: req.Threshold, Enabled: req.Enabled,
	})
	if err != nil {
		writeBalErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSONBal(w, http.StatusOK, map[string]any{"id": id})
}

// Update PUT /f/balance/api/targets/{id}
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeBalErr(w, http.StatusBadRequest, err)
		return
	}
	var req targetReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeBalErr(w, http.StatusBadRequest, err)
		return
	}
	cur, err := h.store.GetTarget(r.Context(), id)
	if err != nil {
		writeBalErr(w, http.StatusNotFound, err)
		return
	}
	cur.Name, cur.BaseURL, cur.Threshold, cur.Enabled = req.Name, req.BaseURL, req.Threshold, req.Enabled
	if req.SK != "" { // 空 SK = 不改
		cur.SK = req.SK
	}
	if err := h.store.UpdateTarget(r.Context(), cur); err != nil {
		writeBalErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSONBal(w, http.StatusOK, map[string]any{"ok": true})
}

// Delete DELETE /f/balance/api/targets/{id}
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeBalErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.store.DeleteTarget(r.Context(), id); err != nil {
		writeBalErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSONBal(w, http.StatusOK, map[string]any{"ok": true})
}

// Trend GET /f/balance/api/targets/{id}/trend
func (h *Handler) Trend(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeBalErr(w, http.StatusBadRequest, err)
		return
	}
	ctx := r.Context()
	t, err := h.store.GetTarget(ctx, id)
	if err != nil {
		writeBalErr(w, http.StatusNotFound, err)
		return
	}
	daily, _ := h.store.DailySince(ctx, id, dayString(nowSec()-7*86400))
	hist, _ := h.store.HistorySince(ctx, id, nowSec()-7*86400)

	var curBal float64
	if last, ok, _ := h.store.LastSuccess(ctx, id); ok {
		curBal = last.Balance
	}
	// 日均消耗 = 近 7 日 balance_daily consumed 均值
	var sum float64
	var n int
	for _, d := range daily {
		sum += d.Consumed
		n++
	}
	var avgDaily float64
	var daysLeft *float64
	if n > 0 {
		avgDaily = sum / float64(n)
		if avgDaily > 0 {
			dl := curBal / avgDaily
			daysLeft = &dl
		}
	}
	var todayConsumed float64
	if len(daily) > 0 {
		todayConsumed = daily[len(daily)-1].Consumed
	}
	type point struct {
		TS      int64   `json:"ts"`
		Balance float64 `json:"balance"`
	}
	pts := make([]point, 0, len(hist))
	for _, p := range hist {
		pts = append(pts, point{TS: p.CheckedAt, Balance: p.Balance})
	}
	writeJSONBal(w, http.StatusOK, map[string]any{
		"name":           t.Name,
		"current_balance": curBal,
		"today_consumed":  todayConsumed,
		"avg_daily":       avgDaily,
		"days_left":       daysLeft,
		"daily":           daily,
		"history":         pts,
	})
}

// TestConn POST /f/balance/api/test-connection
func (h *Handler) TestConn(w http.ResponseWriter, r *http.Request) {
	var req struct {
		BaseURL string `json:"base_url"`
		SK      string `json:"sk"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeBalErr(w, http.StatusBadRequest, err)
		return
	}
	bal, err := h.queryFn(r.Context(), req.BaseURL, req.SK)
	if err != nil {
		writeJSONBal(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSONBal(w, http.StatusOK, map[string]any{"ok": true, "balance": bal})
}

func pathID(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PathValue("id"), 10, 64)
}

func writeJSONBal(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeBalErr(w http.ResponseWriter, code int, err error) {
	writeJSONBal(w, code, map[string]any{"error": err.Error(), "code": "balance_error"})
}
