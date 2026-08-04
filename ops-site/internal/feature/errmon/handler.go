package errmon

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
)

const (
	defaultPageSize = 20
	maxPageSize     = 100
	// maxTrendBuckets 是趋势图的最大数据点数，防超长区间配极小桶宽产出巨量点。
	maxTrendBuckets = 240
)

// Handler 承载 errmon 的 HTTP 接口。
// stations 可为 nil（无站点注册表时），此时业务站列表返回空数组。
type Handler struct {
	store    *Store
	stations *station.Registry
}

// NewHandler 构造 handler。
func NewHandler(store *Store, stations *station.Registry) *Handler {
	return &Handler{store: store, stations: stations}
}

// Stations GET /f/errmon/api/stations
// 只返回业务站（非主站）。不复用外壳的 /api/stations —— 那个返回全部站点且不含
// is_main，而报错监控只从业务站采集，把主站列进筛选器会得到永远为空的结果。
func (h *Handler) Stations(w http.ResponseWriter, _ *http.Request) {
	type stationView struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	out := []stationView{}
	if h.stations != nil {
		for _, st := range h.stations.BusinessStations() {
			out = append(out, stationView{ID: st.ID, Name: st.Name})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"stations": out})
}

// Overview GET /f/errmon/api/overview?station=&range=21600&bucket=300
// 列表页顶部统计：KPI 计数 + 报错趋势（公共/用户侧两条线）+ 状态码分布。
func (h *Handler) Overview(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rangeSec := atoi64Or(q.Get("range"), 6*3600)
	bucketSec := atoi64Or(q.Get("bucket"), 300)
	// 限制桶数，防超长区间配极小桶宽产出巨量数据点。
	if bucketSec <= 0 || rangeSec/bucketSec > maxTrendBuckets {
		bucketSec = rangeSec / maxTrendBuckets
		if bucketSec <= 0 {
			bucketSec = 60
		}
	}
	ov, err := h.store.GetOverview(r.Context(), q.Get("station"),
		time.Now().Unix(), rangeSec, bucketSec)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

// ListEventCalls GET /f/errmon/api/events/{id}/calls?scope=same|other
// 按 request_id 聚合事件内的独立调用。scope=same 为触发用户（Tab②），
// other 为其他用户（Tab③ 展开）。同站重试合并为一行并记 attempts。
func (h *Handler) ListEventCalls(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	trigger, err := h.store.TriggerUser(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	scope := scopeSameUser
	if r.URL.Query().Get("scope") == "other" {
		scope = scopeOtherUser
	}
	items, err := h.store.ListEventCalls(r.Context(), id, scope, trigger)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items, "trigger_user": trigger,
	})
}

// ListEventChannels GET /f/errmon/api/events/{id}/channels
// 按渠道聚合事件内的报错事实（Tab④）。
// 一期只含业务站侧路由渠道；分组优先级/权重需配置快照表，未提供。
func (h *Handler) ListEventChannels(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	items, err := h.store.ListEventChannels(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// ListEvents GET /f/errmon/api/events?station=&status=&kind=&status_code=&start=&end=&p=&page_size=
// 返回报错事件列表（一行 = 一个合并后的事件），含实时聚合的影响用户/令牌/IP/调用数。
func (h *Handler) ListEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := EventFilter{
		StationID:  q.Get("station"),
		Status:     q.Get("status"),
		MergeKind:  q.Get("kind"),
		StatusCode: atoiOr(q.Get("status_code"), 0),
		StartSec:   atoi64Or(q.Get("start"), 0),
		EndSec:     atoi64Or(q.Get("end"), 0),
	}
	page := atoiOr(q.Get("p"), 1)
	pageSize := clampPageSize(atoiOr(q.Get("page_size"), defaultPageSize))

	items, total, err := h.store.ListEvents(r.Context(), f, page, pageSize)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items, "total": total, "page": page, "page_size": pageSize,
	})
}

// GetEvent GET /f/errmon/api/events/{id} 返回单个事件详情（含去重统计）。
func (h *Handler) GetEvent(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	ev, err := h.store.GetEvent(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, errors.New("事件不存在"))
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, ev)
}

// ListEventLogs GET /f/errmon/api/events/{id}/logs?p=&page_size=
// 返回事件下的报错日志明细，按发生时间升序。前端点某条日志时用它的
// station_id + request_id + src_log_id 去调 logaggr 的 /api/trace 看跨站链路。
func (h *Handler) ListEventLogs(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	page := atoiOr(q.Get("p"), 1)
	pageSize := clampPageSize(atoiOr(q.Get("page_size"), defaultPageSize))

	items, total, err := h.store.ListEventLogs(r.Context(), id, page, pageSize)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items, "total": total, "page": page, "page_size": pageSize,
	})
}

// ListEventUsers GET /f/errmon/api/events/{id}/users
// 按用户聚合事件影响面，回答「有几个用户受这个事件影响、各自何时开始报错」。
func (h *Handler) ListEventUsers(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	items, err := h.store.ListEventUsers(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// handleReq 是处置事件的请求体。Operator 仅作展示用；
// 真实操作审计由外壳 serveWithAudit 落 ops_audit（username 从签名 cookie 解，不可伪造）。
type handleReq struct {
	Status     string `json:"status"`     // handled | ignored
	Resolution string `json:"resolution"` // 处理方案 / 不需要处理的原因，必填
	Operator   string `json:"operator"`
}

// HandleEvent POST /f/errmon/api/events/{id}/handle 置事件为已处理或不需要处理。
// 事件离开未处理态后不再接收新日志，同类问题再次发生会新建独立事件。
func (h *Handler) HandleEvent(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req handleReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("请求体解析失败"))
		return
	}
	err := h.store.HandleEvent(r.Context(), id, req.Status, req.Resolution, req.Operator, time.Now().Unix())
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, errors.New("事件不存在"))
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ReopenEvent POST /f/errmon/api/events/{id}/reopen 把事件改回未处理。
// 只影响后续日志能否归入，不迁回改回前已进入其他事件的日志。
func (h *Handler) ReopenEvent(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	err := h.store.ReopenEvent(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, errors.New("事件不存在"))
		return
	}
	if err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// pathID 解析路径变量 {id}；非法时写 400 并返回 false，调用方须立即 return。
func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, errors.New("非法事件 ID"))
		return 0, false
	}
	return id, true
}

func clampPageSize(n int) int {
	if n <= 0 {
		return defaultPageSize
	}
	if n > maxPageSize {
		return maxPageSize
	}
	return n
}

func atoiOr(s string, def int) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return def
}

func atoi64Or(s string, def int64) int64 {
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n
	}
	return def
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}
