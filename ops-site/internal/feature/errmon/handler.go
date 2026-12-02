package errmon

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

const (
	defaultPageSize = 20
	maxPageSize     = 100
)

// Handler 承载 errmon 的 HTTP 接口。
// stations 可为 nil（无站点注册表时），此时业务站列表返回空数组。
type Handler struct {
	store    *Store
	stations *station.Registry
	// backfill 是手动回溯入口，仅联调/补数据用。无上游或无站点注册表时为 nil，
	// 此时对应接口返回 503 而非空指针崩溃。
	backfill func(ctx context.Context, stationID string, from, to int64) (int, error)
	// upFactory 按站点取上游客户端，供计费配置等实时查询。可为 nil。
	upFactory func(stationID string) upstream.Upstream
}

// NewHandler 构造 handler。
func NewHandler(store *Store, stations *station.Registry) *Handler {
	return &Handler{store: store, stations: stations}
}

// WithBackfill 注入手动回溯能力。分开注入而非塞进构造函数：
// 回溯依赖 PollJob，而 PollJob 只在有上游与站点注册表时才构造。
func (h *Handler) WithBackfill(
	fn func(ctx context.Context, stationID string, from, to int64) (int, error),
) *Handler {
	h.backfill = fn
	return h
}

// WithUpstream 注入上游工厂，供计费配置等需要实时查上游的接口使用。
func (h *Handler) WithUpstream(f func(stationID string) upstream.Upstream) *Handler {
	h.upFactory = f
	return h
}

// Backfill POST /f/errmon/api/backfill?station=<id>&days=3
//
// 手动回溯指定业务站最近 N 天的报错日志，用于联调与补数据。
// 不读也不推进定时轮询的游标，与定时任务互不干扰；station 省略则回溯全部业务站。
// days 缺省 3，上限 30（再长应直接查上游，不该由本地归集补）。
func (h *Handler) Backfill(w http.ResponseWriter, r *http.Request) {
	if h.backfill == nil {
		writeErr(w, http.StatusServiceUnavailable,
			errors.New("回溯不可用：未配置上游或站点注册表"))
		return
	}
	days := atoi64Or(r.URL.Query().Get("days"), 3)
	if days <= 0 || days > 30 {
		writeErr(w, http.StatusBadRequest, errors.New("days 需在 1..30"))
		return
	}
	to := time.Now().Unix()
	from := to - days*86400

	targets := []string{}
	if st := r.URL.Query().Get("station"); st != "" {
		targets = append(targets, st)
	} else if h.stations != nil {
		for _, st := range h.stations.BusinessStations() {
			targets = append(targets, st.ID)
		}
	}
	if len(targets) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("无可回溯的业务站"))
		return
	}

	// 单站失败只记进结果不中断其他站，与定时轮询的容错口径一致。
	results := make([]map[string]any, 0, len(targets))
	total := 0
	for _, id := range targets {
		n, err := h.backfill(r.Context(), id, from, to)
		total += n
		item := map[string]any{"station": id, "inserted": n}
		if err != nil {
			item["error"] = err.Error()
		}
		results = append(results, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"from": from, "to": to, "days": days,
		"inserted": total, "stations": results,
	})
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

// Overview GET /f/errmon/api/overview?station=
// 列表页顶部 KPI 计数。
func (h *Handler) Overview(w http.ResponseWriter, r *http.Request) {
	ov, err := h.store.GetOverview(r.Context(), r.URL.Query().Get("station"),
		time.Now().Unix())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

// ListEventCalls GET /f/errmon/api/events/{id}/calls?p=&page_size=&request_id=
// 按 request_id 聚合事件内的独立调用（不分用户），同站重试合并为一行并记 attempts。
// 分页返回：单事件调用数可达数百上千，全量拉会拖慢详情页首屏。
// request_id 为子串筛选，同时比对 request_id 与 upstream_request_id。
func (h *Handler) ListEventCalls(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	page := atoiOr(q.Get("p"), 1)
	pageSize := clampPageSize(atoiOr(q.Get("page_size"), defaultPageSize))

	items, total, err := h.store.ListEventCalls(r.Context(), id, q.Get("request_id"), page, pageSize)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items, "total": total, "page": page, "page_size": pageSize,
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

// ListEvents GET /f/errmon/api/events?station=&status=&request_id=&status_code=&start=&end=&p=&page_size=
// 返回报错事件列表（一行 = 一个合并后的事件），含实时聚合的影响用户/令牌/IP/调用数。
// request_id 命中事件下任意一条日志即返回该事件，用于「这个请求属于哪个事件」。
func (h *Handler) ListEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := EventFilter{
		StationID:  q.Get("station"),
		Status:     q.Get("status"),
		RequestID:  strings.TrimSpace(q.Get("request_id")),
		StatusCode: atoiOr(q.Get("status_code"), 0),
		StartSec:   atoi64Or(q.Get("start"), 0),
		EndSec:     atoi64Or(q.Get("end"), 0),
		// last_from/last_to 按最近一次触发时刻筛，供列表页「最近触发」筛选器用。
		LastFromSec: atoi64Or(q.Get("last_from"), 0),
		LastToSec:   atoi64Or(q.Get("last_to"), 0),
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

// GetEventLog GET /f/errmon/api/events/{id}/logs/{logID}
// 按上游日志 ID 取单条日志明细，供详情弹窗按需加载。
// 事件下日志可达数千条，弹窗不能依赖「先翻页拉全量再本地查找」。
func (h *Handler) GetEventLog(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	logID, err := strconv.ParseInt(r.PathValue("logID"), 10, 64)
	if err != nil || logID <= 0 {
		writeErr(w, http.StatusBadRequest, errors.New("非法日志 ID"))
		return
	}
	lg, err := h.store.GetEventLog(r.Context(), id, logID)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, errors.New("日志不存在"))
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, lg)
}

// Currency GET /f/errmon/api/currency?station=<id>
// 取业务站的计费展示配置（quota→美元换算比、美元→人民币汇率），
// 供详情抽屉把额度换算成人民币。失败时前端静默降级为 '-'，不猜汇率。
func (h *Handler) Currency(w http.ResponseWriter, r *http.Request) {
	if h.upFactory == nil {
		writeErr(w, http.StatusServiceUnavailable, errors.New("上游不可用"))
		return
	}
	up := h.upFactory(r.URL.Query().Get("station"))
	if up == nil {
		writeErr(w, http.StatusBadRequest, errors.New("未知业务站"))
		return
	}
	cfg, err := up.CurrencyConfig(r.Context())
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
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

// GetConfig GET /f/errmon/api/config 读全局告警配置。
func (h *Handler) GetConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.store.GetConfig(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// configReq 是保存配置的请求体。支持保留天数或再次告警阈值的独立或联合更新；
// Operator 仅作展示用（审计同 handleReq 说明）。
type configReq struct {
	RetentionDays    *int   `json:"retention_days"`
	RealertWindowMin *int   `json:"realert_window_min"`
	RealertMinLogs   *int   `json:"realert_min_logs"`
	Operator         string `json:"operator"`
}

// SaveConfig PUT /f/errmon/api/config 保存全局保留期或告警配置。
// 轮询与清理任务每轮重读配置，改动立即生效，无需重启。
func (h *Handler) SaveConfig(w http.ResponseWriter, r *http.Request) {
	var req configReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("请求体解析失败"))
		return
	}
	hasRetention := req.RetentionDays != nil
	hasRealert := req.RealertWindowMin != nil || req.RealertMinLogs != nil
	if !hasRetention && !hasRealert {
		writeErr(w, http.StatusBadRequest, errors.New("缺少可保存的配置项"))
		return
	}
	if hasRetention {
		if err := ValidateRetentionDays(*req.RetentionDays); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	var cfg Config
	if hasRealert {
		if req.RealertWindowMin != nil {
			cfg.RealertWindowMin = *req.RealertWindowMin
		}
		if req.RealertMinLogs != nil {
			cfg.RealertMinLogs = *req.RealertMinLogs
		}
		if err := ValidateConfig(cfg); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	if hasRetention {
		if err := h.store.SaveRetention(r.Context(), *req.RetentionDays); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	if hasRealert {
		if err := h.store.SaveConfig(r.Context(), cfg, req.Operator, time.Now().Unix()); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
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
