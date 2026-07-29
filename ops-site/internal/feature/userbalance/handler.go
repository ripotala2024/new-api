package userbalance

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// Handler 提供跨站看板查询 + 站点阈值配置 + 监控名单 CRUD + 告警人工静默。
type Handler struct {
	store    *Store
	stations *station.Registry
	collect  *collector
	gate     *alertGate
}

// NewHandler 构造 handler。gate 为 nil 时 ack 接口回 503（其余功能不受影响）。
func NewHandler(store *Store, stations *station.Registry, c *collector, gate *alertGate) *Handler {
	return &Handler{store: store, stations: stations, collect: c, gate: gate}
}

// Overview GET /api/overview?station=&kind=&keyword=&group=&status=&only_watched=&only_below=
//
// station 为空表示聚合全部站点。跨站聚合在 ops 侧完成：逐站拉全量后合并，
// 单站失败不影响其余站点（失败信息随 errors 字段返回，前端展示为局部降级）。
func (h *Handler) Overview(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	targets := h.targetStations(q.Get("station"))
	if len(targets) == 0 {
		writeErr(w, http.StatusBadGateway, "没有可用站点，请先在「数据源设置」添加运营站点")
		return
	}

	watches, err := h.store.ListWatches(r.Context(), "")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	watchIdx := map[stateKey]Watch{}
	for _, x := range watches {
		watchIdx[stateKey{x.StationID, x.Kind, x.ObjectID}] = x
	}
	states, err := h.store.ListAlertStates(r.Context(), "")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	checks, err := h.store.ListChecks(r.Context(), "")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	var (
		items      []itemView
		failures   []stationFailure
		stationSum []stationSummary
	)
	for _, st := range targets {
		snap := h.collect.collectStation(r.Context(), st.ID, st.Name)
		if snap.Err != nil {
			failures = append(failures, stationFailure{StationID: st.ID, StationName: st.Name, Error: snap.Err.Error()})
			continue
		}
		cfg, err := h.store.GetStationConfig(r.Context(), st.ID)
		if err != nil {
			failures = append(failures, stationFailure{StationID: st.ID, StationName: st.Name, Error: err.Error()})
			continue
		}
		_, symbol, _ := snap.Currency.DisplayScale()
		sum := stationSummary{StationID: st.ID, StationName: st.Name,
			UserCount: len(snap.Users), TokenCount: len(snap.Tokens),
			CurrencySymbol: symbol, DisplayType: snap.Currency.QuotaDisplayType,
			Truncated: snap.UsersTrunc || snap.TokensTrunc}
		for _, objs := range [][]ObjectView{snap.Users, snap.Tokens} {
			for _, obj := range objs {
				it := h.toItem(obj, cfg, snap.Currency, watchIdx, states, checks)
				if it.State == stateBelow {
					sum.BelowCount++
				}
				if it.ExpiryState == expirySoon || it.ExpiryState == expiryExpired {
					sum.ExpiringCount++
				}
				items = append(items, it)
			}
		}
		stationSum = append(stationSum, sum)
	}

	items = filterItems(items, q)
	// 默认排序：告警对象置顶，其次按余额升序，让最危险的排在最前。
	sort.SliceStable(items, func(i, j int) bool {
		ai, aj := items[i].alerting(), items[j].alerting()
		if ai != aj {
			return ai
		}
		return items[i].Quota < items[j].Quota
	})

	writeJSON(w, http.StatusOK, overviewResp{
		Items: items, Stations: stationSum, Errors: failures, Total: len(items),
	})
}

// toItem 把对象视图叠加名单/阈值/判定态/收敛态，产出前端消费的行。
// cur 用于把 quota 换算成展示金额（BalanceDisplay 等），与业务站口径一致。
func (h *Handler) toItem(obj ObjectView, cfg StationConfig, cur upstream.CurrencyConfig,
	watchIdx map[stateKey]Watch, states map[alertKey]AlertState,
	checks map[stateKey]CheckResult) itemView {

	key := stateKey{obj.StationID, obj.Kind, obj.ObjectID}
	it := itemView{ObjectView: obj}
	w, watched := watchIdx[key]
	it.Watched = watched
	if watched {
		it.WatchID = w.ID
		it.WatchEnabled = w.Enabled
		it.OverrideThreshold = w.Threshold
		it.OverrideExpiryDays = w.ExpiryDays
	}
	// 阈值展示口径与 job 判定口径保持一致：未入名单的对象按站点默认试算，
	// 让运维在加入监控前就能看到「按当前阈值它是否会告警」。
	probe := w
	if !watched {
		probe = Watch{Kind: obj.Kind}
	}
	it.EffectiveThreshold = EffectiveThreshold(probe, cfg)
	it.EffectiveExpiryDays = EffectiveExpiryDays(probe, cfg)
	if !obj.Unlimited {
		it.State = StateOf(obj.Quota, it.EffectiveThreshold)
	} else {
		it.State = stateOK
	}
	if obj.Kind == KindToken {
		it.ExpiryState = ExpiryStateOf(obj.ExpiredTime, nowSec(), it.EffectiveExpiryDays)
	} else {
		it.ExpiryState = expiryOK
	}
	if c, ok := checks[key]; ok {
		it.LastCheckedAt = c.CheckedAt
	}
	// 收敛摘要：取两类告警里已发次数最多的一条，供页面显示「第 N/3 报」与静默态。
	for _, at := range []string{AlertTypeBalance, AlertTypeExpiry} {
		a, ok := states[alertKey{key, at}]
		if !ok {
			continue
		}
		if a.SentCount > it.AlertSentCount {
			it.AlertSentCount = a.SentCount
		}
		if a.Acked {
			it.AlertAcked = true
		}
	}
	// 展示金额：按站点显示口径换算，与用户在业务站看到的一致。
	_, symbol, _ := cur.DisplayScale()
	it.CurrencySymbol = symbol
	it.BalanceDisplay = formatMoney(cur, obj.Quota)
	it.UsedDisplay = formatMoney(cur, obj.UsedQuota)
	if it.EffectiveThreshold > 0 {
		it.ThresholdDisplay = formatMoney(cur, it.EffectiveThreshold)
	}
	if it.OverrideThreshold > 0 {
		it.OverrideThresholdInput = cur.QuotaToDisplay(it.OverrideThreshold)
	}
	return it
}

// AckWatch POST /api/ack/{id}：人工确认静默某名单对象的活跃告警，提前停止后续提醒。
// 与 datasource 监控页的「🔕 静默」语义一致；条件恢复后由 job 的 Resolve 自动重置。
func (h *Handler) AckWatch(w http.ResponseWriter, r *http.Request) {
	if h.gate == nil {
		writeErr(w, http.StatusServiceUnavailable, "告警收敛不可用")
		return
	}
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ws, err := h.store.ListWatches(r.Context(), "")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, x := range ws {
		if x.ID != id {
			continue
		}
		if err := h.gate.Ack(r.Context(), stateKey{x.StationID, x.Kind, x.ObjectID}); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	writeErr(w, http.StatusBadRequest, "名单条目不存在")
}

// filterItems 应用查询过滤。全部在内存做：数据已跨站聚合，无法下推到单站 REST。
func filterItems(items []itemView, q map[string][]string) []itemView {
	get := func(k string) string {
		if v, ok := q[k]; ok && len(v) > 0 {
			return v[0]
		}
		return ""
	}
	kind := get("kind")
	keyword := strings.ToLower(strings.TrimSpace(get("keyword")))
	group := get("group")
	status, _ := strconv.Atoi(get("status"))
	onlyWatched := get("only_watched") == "1"
	onlyBelow := get("only_below") == "1"

	out := make([]itemView, 0, len(items))
	for _, it := range items {
		if kind != "" && it.Kind != kind {
			continue
		}
		if group != "" && it.Group != group {
			continue
		}
		if status > 0 && it.Status != status {
			continue
		}
		if onlyWatched && !it.Watched {
			continue
		}
		if onlyBelow && !it.alerting() {
			continue
		}
		if keyword != "" &&
			!strings.Contains(strings.ToLower(it.Name), keyword) &&
			!strings.Contains(strings.ToLower(it.Owner), keyword) {
			continue
		}
		out = append(out, it)
	}
	return out
}

// targetStations 解析目标站点：指定 id 则单站，为空则全部站点（跨站聚合）。
func (h *Handler) targetStations(id string) []station.Station {
	all := h.stations.All()
	if id == "" {
		return all
	}
	for _, s := range all {
		if s.ID == id {
			return []station.Station{s}
		}
	}
	return nil
}

// Stations GET /api/stations 返回站点列表 + 各站阈值配置，供前端下拉与配置卡渲染。
// 只回 id/name，不泄露 base_url / SK。
func (h *Handler) Stations(w http.ResponseWriter, r *http.Request) {
	all := h.stations.All()
	out := make([]stationConfigView, 0, len(all))
	for _, s := range all {
		cfg, err := h.store.GetStationConfig(r.Context(), s.ID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		cur := h.collect.currencyOf(r.Context(), s.ID)
		_, symbol, _ := cur.DisplayScale()
		out = append(out, stationConfigView{
			StationID: s.ID, StationName: s.Name,
			UserThreshold: cfg.UserThreshold, TokenThreshold: cfg.TokenThreshold,
			UserThresholdDisp:  cur.QuotaToDisplay(cfg.UserThreshold),
			TokenThresholdDisp: cur.QuotaToDisplay(cfg.TokenThreshold),
			CurrencySymbol:     symbol, DisplayType: cur.QuotaDisplayType,
			ExpiryDays: cfg.ExpiryDays, UpdatedAt: cfg.UpdatedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"stations": out})
}

// UpsertConfig PUT /api/config 写某站点默认阈值配置。
// 阈值按该站显示货币填写（与业务站看到的口径一致），后端用 CurrencyConfig 转回 quota 存储。
func (h *Handler) UpsertConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		StationID      string  `json:"station_id"`
		UserThreshold  float64 `json:"user_threshold"`  // 显示货币数值
		TokenThreshold float64 `json:"token_threshold"` // 显示货币数值
		ExpiryDays     int     `json:"expiry_days"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.StationID == "" {
		writeErr(w, http.StatusBadRequest, "station_id 不能为空")
		return
	}
	if _, ok := h.stations.Get(req.StationID); !ok {
		writeErr(w, http.StatusBadRequest, "站点不存在："+req.StationID)
		return
	}
	if req.UserThreshold < 0 || req.TokenThreshold < 0 || req.ExpiryDays < 0 {
		writeErr(w, http.StatusBadRequest, "阈值与天数不能为负")
		return
	}
	cur := h.collect.currencyOf(r.Context(), req.StationID)
	if err := h.store.UpsertStationConfig(r.Context(), StationConfig{
		StationID:      req.StationID,
		UserThreshold:  cur.DisplayToQuota(req.UserThreshold),
		TokenThreshold: cur.DisplayToQuota(req.TokenThreshold),
		ExpiryDays:     req.ExpiryDays,
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ListWatches GET /api/watches?station= 列出监控名单。
func (h *Handler) ListWatches(w http.ResponseWriter, r *http.Request) {
	ws, err := h.store.ListWatches(r.Context(), r.URL.Query().Get("station"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	station := r.URL.Query().Get("station")
	states, err := h.store.ListAlertStates(r.Context(), station)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	checks, err := h.store.ListChecks(r.Context(), station)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// 缓存各站货币配置，避免每条名单都打一次 /api/status。
	curCache := map[string]upstream.CurrencyConfig{}
	curOf := func(sid string) upstream.CurrencyConfig {
		if c, ok := curCache[sid]; ok {
			return c
		}
		c := h.collect.currencyOf(r.Context(), sid)
		curCache[sid] = c
		return c
	}
	out := make([]watchView, 0, len(ws))
	for _, x := range ws {
		v := watchView{Watch: x}
		cur := curOf(x.StationID)
		_, v.CurrencySymbol, _ = cur.DisplayScale()
		if x.Threshold > 0 {
			v.ThresholdDisplay = formatMoney(cur, x.Threshold)
		}
		key := stateKey{x.StationID, x.Kind, x.ObjectID}
		if c, ok := checks[key]; ok {
			v.State, v.Balance, v.LastCheckedAt = c.State, c.Balance, c.CheckedAt
			v.BalanceDisplay = formatMoney(cur, c.Balance)
		}
		for _, at := range []string{AlertTypeBalance, AlertTypeExpiry} {
			a, ok := states[alertKey{key, at}]
			if !ok {
				continue
			}
			if at == AlertTypeExpiry {
				v.ExpiryState = a.Detail
			}
			if a.SentCount > v.AlertSentCount {
				v.AlertSentCount = a.SentCount
			}
			if a.Acked {
				v.AlertAcked = true
			}
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"watches": out})
}

// CreateWatch POST /api/watches 把对象加入监控名单（已存在则更新快照与覆盖值）。
func (h *Handler) CreateWatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		StationID  string  `json:"station_id"`
		Kind       string  `json:"kind"`
		ObjectID   int64   `json:"object_id"`
		ObjectName string  `json:"object_name"`
		Owner      string  `json:"owner"`
		Threshold  float64 `json:"threshold"` // 显示货币数值，0=不覆盖
		ExpiryDays int     `json:"expiry_days"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, ok := h.stations.Get(req.StationID); !ok {
		writeErr(w, http.StatusBadRequest, "站点不存在："+req.StationID)
		return
	}
	if req.ObjectID <= 0 {
		writeErr(w, http.StatusBadRequest, "object_id 必须为正整数")
		return
	}
	if req.Threshold < 0 || req.ExpiryDays < 0 {
		writeErr(w, http.StatusBadRequest, "阈值与天数不能为负")
		return
	}
	cur := h.collect.currencyOf(r.Context(), req.StationID)
	id, err := h.store.UpsertWatch(r.Context(), Watch{
		StationID: req.StationID, Kind: req.Kind, ObjectID: req.ObjectID,
		ObjectName: req.ObjectName, Owner: req.Owner,
		Threshold: cur.DisplayToQuota(req.Threshold), ExpiryDays: req.ExpiryDays, Enabled: true,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

// UpdateWatch PUT /api/watches/{id} 改覆盖阈值 / 临期天数 / 启停。
func (h *Handler) UpdateWatch(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		Threshold  float64 `json:"threshold"` // 显示货币数值
		ExpiryDays int     `json:"expiry_days"`
		Enabled    bool    `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Threshold < 0 || req.ExpiryDays < 0 {
		writeErr(w, http.StatusBadRequest, "阈值与天数不能为负")
		return
	}
	sid, found, err := h.store.GetWatchStation(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		writeErr(w, http.StatusBadRequest, "名单条目不存在")
		return
	}
	cur := h.collect.currencyOf(r.Context(), sid)
	if err := h.store.UpdateWatch(r.Context(), id, cur.DisplayToQuota(req.Threshold), req.ExpiryDays, req.Enabled); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// DeleteWatch DELETE /api/watches/{id} 移出监控名单。
func (h *Handler) DeleteWatch(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.store.DeleteWatch(r.Context(), id); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// pathID 取路由 {id} 段并解析为正整数。
func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errInvalidID
	}
	return id, nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// writeErr 统一错误体 {error:...}，与其余 feature 的前端约定一致。
func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
