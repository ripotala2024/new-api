package logsync

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
)

// Handler 承载 logsync 的 HTTP 接口。
// stations 可为 nil（无站点注册表时站点下拉返回空数组）；
// runner 可为 nil（此时「立即同步」返回 503，其余接口正常）。
type Handler struct {
	store    *Store
	stations *station.Registry
	runner   *SyncJob
}

// NewHandler 构造 handler。
func NewHandler(store *Store, stations *station.Registry, runner *SyncJob) *Handler {
	return &Handler{store: store, stations: stations, runner: runner}
}

// Stations GET /f/logsync/api/stations
// 返回全部站点供源站/目标站下拉选择。不区分主站与业务站：
// 同步方向由用户显式配置，任意站点都可作为源或目标。
func (h *Handler) Stations(w http.ResponseWriter, _ *http.Request) {
	type stationView struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		IsMain bool   `json:"is_main"`
	}
	out := []stationView{}
	if h.stations != nil {
		for _, st := range h.stations.All() {
			out = append(out, stationView{ID: st.ID, Name: st.Name, IsMain: st.IsMain})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"stations": out})
}

// ListRules GET /f/logsync/api/rules 返回全部同步规则（含站点展示名）。
func (h *Handler) ListRules(w http.ResponseWriter, r *http.Request) {
	rules, err := h.store.ListRules(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out := make([]RuleView, 0, len(rules))
	for _, ru := range rules {
		out = append(out, RuleView{
			Rule:           ru,
			SrcStationName: h.stationName(ru.SrcStation),
			DstStationName: h.stationName(ru.DstStation),
			LogTypeName:    logTypeName(ru.LogType),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": out})
}

// stationName 返回站点展示名，站点已删除时回落其 id 并加标记，
// 让用户能看出该规则指向了失效站点而非显示空白。
func (h *Handler) stationName(id string) string {
	if h.stations != nil {
		if st, ok := h.stations.Get(id); ok && st.Name != "" {
			return st.Name
		}
	}
	return id + "（已失效）"
}

// ruleReq 是新增/编辑规则的请求体。
type ruleReq struct {
	Name       string `json:"name"`
	SrcStation string `json:"src_station"`
	DstStation string `json:"dst_station"`
	LogType    int    `json:"log_type"`
	Enabled    bool   `json:"enabled"`
}

// CreateRule POST /f/logsync/api/rules 新增同步规则。
func (h *Handler) CreateRule(w http.ResponseWriter, r *http.Request) {
	var req ruleReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("请求体解析失败"))
		return
	}
	if err := h.validateStations(req.SrcStation, req.DstStation); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if !validLogType(req.LogType) {
		writeErr(w, http.StatusBadRequest, errors.New("非法日志类型"))
		return
	}
	id, err := h.store.CreateRule(r.Context(), Rule{
		Name: req.Name, SrcStation: req.SrcStation, DstStation: req.DstStation,
		LogType: req.LogType, Enabled: req.Enabled,
	})
	if err != nil {
		writeErr(w, statusForStoreErr(err), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

// UpdateRule PUT /f/logsync/api/rules/{id} 更新规则（不含游标）。
func (h *Handler) UpdateRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req ruleReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("请求体解析失败"))
		return
	}
	if err := h.validateStations(req.SrcStation, req.DstStation); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if !validLogType(req.LogType) {
		writeErr(w, http.StatusBadRequest, errors.New("非法日志类型"))
		return
	}
	err := h.store.UpdateRule(r.Context(), Rule{
		ID: id, Name: req.Name, SrcStation: req.SrcStation,
		DstStation: req.DstStation, LogType: req.LogType, Enabled: req.Enabled,
	})
	if err != nil {
		writeErr(w, statusForStoreErr(err), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// DeleteRule DELETE /f/logsync/api/rules/{id} 删除规则。
func (h *Handler) DeleteRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := h.store.DeleteRule(r.Context(), id); err != nil {
		writeErr(w, statusForStoreErr(err), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ToggleRule POST /f/logsync/api/rules/{id}/toggle 启停规则。
func (h *Handler) ToggleRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("请求体解析失败"))
		return
	}
	if err := h.store.SetEnabled(r.Context(), id, req.Enabled); err != nil {
		writeErr(w, statusForStoreErr(err), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ResetCursor POST /f/logsync/api/rules/{id}/reset 重置游标以回溯补数。
// cursor_sec 省略或为 0 表示回到「首次运行」态（只补最近 defaultWindowSec）。
// 注意单轮回溯跨度受 maxCatchUpSec 限制，置到很早的时间点需多轮才能追平。
func (h *Handler) ResetCursor(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		CursorSec int64 `json:"cursor_sec"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("请求体解析失败"))
		return
	}
	if err := h.store.ResetCursor(r.Context(), id, req.CursorSec); err != nil {
		writeErr(w, statusForStoreErr(err), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// RunRule POST /f/logsync/api/rules/{id}/run 立即同步一轮（不等下一个 tick）。
// 同步在请求内同步完成，故窗口较大时响应会慢；受 maxCatchUpSec 限制不会无界。
func (h *Handler) RunRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if h.runner == nil {
		writeErr(w, http.StatusServiceUnavailable, errors.New("同步任务未启用（缺少站点配置）"))
		return
	}
	rule, err := h.store.GetRule(r.Context(), id)
	if err != nil {
		writeErr(w, statusForStoreErr(err), err)
		return
	}
	stat, err := h.runner.SyncRule(r.Context(), rule)
	if err != nil {
		// 失败原因同样落库，让列表页的状态与本次手动触发结果一致。
		if markErr := h.store.MarkFailed(r.Context(), id, err.Error()); markErr != nil {
			writeErr(w, http.StatusInternalServerError, markErr)
			return
		}
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "stat": stat})
}

// validateStations 校验源/目标站非空、不相同，且都在站点注册表中存在。
// 提前拦截可让用户在保存时就看到「站点不存在」，而不是等同步失败后才发现。
func (h *Handler) validateStations(src, dst string) error {
	if src == "" || dst == "" {
		return errors.New("源站与目标站不能为空")
	}
	if src == dst {
		return ErrSameStation
	}
	if h.stations == nil {
		return nil
	}
	if _, ok := h.stations.Get(src); !ok {
		return errors.New("源站不存在：" + src)
	}
	if _, ok := h.stations.Get(dst); !ok {
		return errors.New("目标站不存在：" + dst)
	}
	return nil
}

// validLogType 校验日志类型合法（0 全部，1..5 为官方类型）。
func validLogType(t int) bool {
	_, ok := logTypeNames[t]
	return ok
}

// statusForStoreErr 把 store 错误映射为 HTTP 状态码：
// 规则不存在 → 404，冲突/校验类 → 400。
func statusForStoreErr(err error) int {
	switch {
	case errors.Is(err, ErrRuleNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrDuplicateRoute), errors.Is(err, ErrSameStation):
		return http.StatusBadRequest
	default:
		return http.StatusBadRequest
	}
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, errors.New("非法规则 ID"))
		return 0, false
	}
	return id, true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}
