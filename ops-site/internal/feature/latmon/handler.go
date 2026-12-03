package latmon

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
)

const (
	defaultPageSize = 20
	maxPageSize     = 100
)

// Handler 承载 latmon 的 HTTP 接口。
// stations 可为 nil（无站点注册表时），此时主站列表返回空数组。
type Handler struct {
	store    *Store
	stations *station.Registry
}

// NewHandler 构造 handler。
func NewHandler(store *Store, stations *station.Registry) *Handler {
	return &Handler{store: store, stations: stations}
}

// Stations GET /f/latmon/api/stations 返回主站列表，供页面筛选下拉。
// 只给主站：延迟观测的数据源就是主站，列出业务站会让人以为可以筛却永远筛不到数据。
func (h *Handler) Stations(w http.ResponseWriter, _ *http.Request) {
	type item struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	items := []item{}
	if h.stations != nil {
		for _, st := range h.stations.MainStations() {
			name := st.Name
			if name == "" {
				name = st.ID
			}
			items = append(items, item{ID: st.ID, Name: name})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// GetConfig GET /f/latmon/api/config 读全局判定配置。
func (h *Handler) GetConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.store.GetConfig(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// configReq 是保存配置的请求体。Operator 仅作展示用；
// 真实操作审计由外壳 serveWithAudit 落 ops_audit（username 从签名 cookie 解，不可伪造）。
type configReq struct {
	ThresholdMs int64  `json:"threshold_ms"`
	RatioPct    int    `json:"ratio_pct"`
	WindowSec   int    `json:"window_sec"`
	PollSec     int    `json:"poll_sec"`
	MinSamples  int    `json:"min_samples"`
	RetentionDays *int `json:"retention_days"`
	Operator    string `json:"operator"`
}

// SaveConfig PUT /f/latmon/api/config 保存全局判定配置。
// 改动立即对下一轮判定生效（轮询任务每轮重读配置），不需要重启。
func (h *Handler) SaveConfig(w http.ResponseWriter, r *http.Request) {
	var req configReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("请求体解析失败"))
		return
	}
	cfg := Config{
		ThresholdMs: req.ThresholdMs,
		RatioPct:    req.RatioPct,
		WindowSec:   req.WindowSec,
		PollSec:     req.PollSec,
		MinSamples:  req.MinSamples,
	}
	if req.RetentionDays != nil {
		if *req.RetentionDays < 1 || *req.RetentionDays > 365 {
			writeErr(w, http.StatusBadRequest, errors.New("保留天数需在 1..365 之间"))
			return
		}
		cfg.RetentionDays = *req.RetentionDays
	}
	if err := ValidateConfig(cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.store.SaveConfig(r.Context(), cfg, req.Operator, time.Now().Unix()); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// Overview GET /f/latmon/api/overview 返回顶部 KPI。
func (h *Handler) Overview(w http.ResponseWriter, r *http.Request) {
	ov, err := h.store.LoadOverview(r.Context(), todayStartSec())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

// todayStartSec 返回「今天零点」的 Unix 秒，按 CST 计算。
// 容器默认 UTC，用本地零点会让「今日新增」在国内下午 4 点前后跳变。
func todayStartSec() int64 {
	now := time.Now().In(alertTimeZone)
	y, m, d := now.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, alertTimeZone).Unix()
}

// ListEvents GET /f/latmon/api/events 分页查延迟事件。
func (h *Handler) ListEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := EventFilter{
		StationID:    q.Get("station"),
		Status:       q.Get("status"),
		ChannelID:    atoi64Or(q.Get("channel_id"), 0),
		ModelName:    q.Get("model"),
		StartSec:     atoi64Or(q.Get("start"), 0),
		EndSec:       atoi64Or(q.Get("end"), 0),
		MinLatencyMs: atoi64Or(q.Get("min_latency_ms"), 0),
	}
	if f.Status != "" && f.Status != StatusUnhandled &&
		f.Status != StatusHandled && f.Status != StatusIgnored {
		writeErr(w, http.StatusBadRequest, errors.New("status 取值非法"))
		return
	}
	page, pageSize := pageParams(q.Get("page"), q.Get("page_size"))
	items, total, err := h.store.ListEvents(r.Context(), f, page, pageSize)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if items == nil {
		items = []Event{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items, "total": total, "page": page, "page_size": pageSize,
	})
}

// GetEvent GET /f/latmon/api/events/{id} 取单条事件详情。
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

// ListEventSamples GET /f/latmon/api/events/{id}/samples 查事件下的命中样本。
func (h *Handler) ListEventSamples(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	page, pageSize := pageParams(r.URL.Query().Get("page"), r.URL.Query().Get("page_size"))

	// scope=window 只看最近一个判定窗口（即当前越线依据的那批调用），
	// 其余值看全部。窗口长度取实时配置，配置改了这里跟着变。
	var sinceSec int64
	windowSec := 0
	if r.URL.Query().Get("scope") == "window" {
		cfg, err := h.store.GetConfig(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		windowSec = cfg.WindowSec
		sinceSec = time.Now().Unix() - int64(cfg.WindowSec)
	}

	items, total, err := h.store.ListEventSamples(r.Context(), id, sinceSec, page, pageSize)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if items == nil {
		items = []Sample{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items, "total": total, "page": page, "page_size": pageSize,
		"window_sec": windowSec,
	})
}

// handleReq 是处置事件的请求体。Operator 仅作展示用（审计同 configReq 说明）。
type handleReq struct {
	Status     string `json:"status"`     // handled | ignored
	Resolution string `json:"resolution"` // 处理方案 / 不需要处理的原因，必填
	Operator   string `json:"operator"`
}

// HandleEvent POST /f/latmon/api/events/{id}/handle 置事件为已处理或不需要处理。
// 事件离开未处理态后不再累加新样本，同一渠道模型再次超标会新建独立事件。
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
	err := h.store.HandleEvent(r.Context(), id, req.Status,
		strings.TrimSpace(req.Resolution), req.Operator, time.Now().Unix())
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, errors.New("事件不存在或已被处置"))
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ReopenEvent POST /f/latmon/api/events/{id}/reopen 把事件改回未处理。
// 只影响后续样本能否归入，不迁回改回前已进入其他事件的样本。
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
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- 通用工具 ---

// pathID 解析路径参数 {id}；非法时已写好响应并返回 ok=false。
func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, errors.New("id 非法"))
		return 0, false
	}
	return id, true
}

// pageParams 解析分页参数，越界回落默认值。
func pageParams(pageStr, sizeStr string) (int, int) {
	page := int(atoi64Or(pageStr, 1))
	if page < 1 {
		page = 1
	}
	size := int(atoi64Or(sizeStr, defaultPageSize))
	if size < 1 || size > maxPageSize {
		size = defaultPageSize
	}
	return page, size
}

// atoi64Or 解析十进制整数，空串或非法时返回 def。
func atoi64Or(s string, def int64) int64 {
	if s == "" {
		return def
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return def
	}
	return n
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}
