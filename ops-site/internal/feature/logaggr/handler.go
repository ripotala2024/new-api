package logaggr

import (
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strconv"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// StationInfo 是链路追踪需要的主站标识（id + 展示名），由外壳按需注入。
type StationInfo struct {
	ID   string
	Name string
}

// Handler 持有按 station 取上游客户端的工厂。模块不持有 SK。
type Handler struct {
	upstream      func(stationID string) upstream.Upstream
	traceUpstream func(stationID string) upstream.Upstream
	// mainStations 返回被标记为主站的站点集合，供 /api/trace 跨站检索上游请求 ID。
	// 可为 nil（未注入时链路仅做当前站 request_id 检索，不跨站）。
	mainStations func() []StationInfo
}

// New 构造 logaggr handler。
func New(up func(stationID string) upstream.Upstream) *Handler {
	if up == nil {
		up = func(string) upstream.Upstream { return nil }
	}
	return &Handler{upstream: up, traceUpstream: up}
}

// WithTraceUpstream 仅切换请求链路的日志客户端，不改变查询、统计或后台轮询。
func (h *Handler) WithTraceUpstream(fn func(string) upstream.Upstream) *Handler {
	if fn != nil {
		h.traceUpstream = fn
	}
	return h
}

// WithMainStations 注入主站集合来源，启用 /api/trace 的跨站上游追链。返回自身便于链式调用。
func (h *Handler) WithMainStations(fn func() []StationInfo) *Handler {
	h.mainStations = fn
	return h
}

// Query GET /f/logaggr/api/query?station=cn&type=&...&p=&page_size=
// 单站点全类型全字段日志查询，代理官方 GET /api/log/。
func (h *Handler) Query(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	atoi := func(k string) int { n, _ := strconv.Atoi(q.Get(k)); return n }
	atoi64 := func(k string) int64 { n, _ := strconv.ParseInt(q.Get(k), 10, 64); return n }

	f := upstream.LogFilter{
		Type:              atoi("type"),
		StartSec:          atoi64("start_timestamp"),
		EndSec:            atoi64("end_timestamp"),
		Username:          q.Get("username"),
		TokenName:         q.Get("token_name"),
		ModelName:         q.Get("model_name"),
		ChannelID:         atoi("channel"),
		Group:             q.Get("group"),
		RequestID:         q.Get("request_id"),
		UpstreamRequestID: q.Get("upstream_request_id"),
		StreamStatus:      q.Get("stream_status"),
	}
	page := atoi("p")
	if page <= 0 {
		page = 1
	}
	pageSize := atoi("page_size")
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}

	up := h.resolveUpstream(w, q.Get("station"))
	if up == nil {
		return
	}
	rows, total, err := up.LogList(r.Context(), f, page, pageSize)
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}

	items := make([]LogView, 0, len(rows))
	for _, lg := range rows {
		items = append(items, LogView{
			ID: lg.ID, Type: lg.Type, TypeName: logTypeName(lg.Type), CreatedAt: lg.CreatedAt,
			ChannelID: lg.ChannelID, ChannelName: lg.ChannelName, Username: lg.Username,
			TokenName: lg.TokenName, TokenID: lg.TokenID, ModelName: lg.ModelName,
			Quota: lg.Quota, PromptTokens: lg.PromptTokens, CompletionTokens: lg.CompletionTokens,
			UseTime: lg.UseTime, IsStream: lg.IsStream, Group: lg.Group, IP: lg.IP,
			RequestID: lg.RequestID, UpstreamRequestID: lg.UpstreamRequestID,
			Content: lg.Content, Other: lg.Other, ParsedOther: parseOther(lg.Other),
		})
	}
	writeJSON(w, http.StatusOK, QueryResult{Items: items, Total: total, Page: page, PageSize: pageSize})
}

const traceWindowPadSec int64 = 1800

// traceTimeWindow 解析链路查询的时间窗：显式传入 start_timestamp / end_timestamp 时原样使用；
// 否则若带了基准 created_at，自动收窄为 [created_at-30m, created_at+30m]，避免打向分析站时触发全历史扫描。
func traceTimeWindow(q url.Values) (startSec, endSec int64) {
	atoi64 := func(k string) int64 { n, _ := strconv.ParseInt(q.Get(k), 10, 64); return n }
	startSec = atoi64("start_timestamp")
	endSec = atoi64("end_timestamp")
	if startSec > 0 || endSec > 0 {
		return startSec, endSec
	}
	createdAt := atoi64("created_at")
	if createdAt <= 0 {
		return 0, 0
	}
	startSec = createdAt - traceWindowPadSec
	if startSec < 1 {
		startSec = 1
	}
	return startSec, createdAt + traceWindowPadSec
}

func traceWindowFromRows(rows []upstream.LogRow) (startSec, endSec int64) {
	var minTS, maxTS int64
	for _, r := range rows {
		if r.CreatedAt <= 0 {
			continue
		}
		if minTS == 0 || r.CreatedAt < minTS {
			minTS = r.CreatedAt
		}
		if r.CreatedAt > maxTS {
			maxTS = r.CreatedAt
		}
	}
	if minTS == 0 {
		return 0, 0
	}
	startSec = minTS - traceWindowPadSec
	if startSec < 1 {
		startSec = 1
	}
	return startSec, maxTS + traceWindowPadSec
}

// Trace GET /f/logaggr/api/trace?station=cn&request_id=xxx&upstream_request_id=yyy&id=123&created_at=...
// 聚合同一次请求的完整链路日志，供详情抽屉的「请求链路」时间线：
//   - 本站链路：用 request_id 在当前 station 查全类型日志（重试/降级链，每个渠道一条错误 + 可能一条消费）。
//   - 上游链路：若有 upstream_request_id，把它当作 request_id 在主站集合内逐个检索（跨站追链）。
//
// 结果按 created_at 升序返回；id 命中的那条标记 is_current=true 供前端高亮。
// 单个主站查询失败不影响整体，记入 errors 供前端提示。
func (h *Handler) Trace(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	station := q.Get("station")
	requestID := q.Get("request_id")
	upstreamRequestID := q.Get("upstream_request_id")
	currentID, _ := strconv.ParseInt(q.Get("id"), 10, 64)
	startSec, endSec := traceTimeWindow(q)

	if requestID == "" && upstreamRequestID == "" {
		writeJSON(w, http.StatusOK, TraceResult{Nodes: []TraceNode{}})
		return
	}

	errs := make([]TraceError, 0)

	// 第 1 步：拿本站全量重试链（同一 request_id 的所有业务站日志），按时间升序即发起顺序。
	var localRows []upstream.LogRow
	if requestID != "" {
		up := h.traceUpstream(station)
		if up == nil {
			errs = append(errs, TraceError{StationID: station, Source: TraceKindLocal, Message: "station not found or not configured"})
		} else {
			rows, _, err := up.LogList(r.Context(), upstream.LogFilter{
				RequestID: requestID,
				StartSec:  startSec,
				EndSec:    endSec,
			}, 1, maxPageSize)
			if err != nil {
				errs = append(errs, TraceError{StationID: station, Source: TraceKindLocal, Message: traceErrMsg(err)})
			} else {
				localRows = rows
			}
		}
	}
	sortLogRows(localRows)

	// 第 2 步：按出现顺序收集本站各次发起的 upstream_request_id（去重、保序）。
	// 若无本站数据但直接带了 upstream_request_id（点开的就是无本站链路的场景），也纳入。
	upstreamIDs := collectUpstreamIDs(localRows, upstreamRequestID)

	upStart, upEnd := startSec, endSec
	if upStart == 0 && upEnd == 0 {
		upStart, upEnd = traceWindowFromRows(localRows)
	}

	// 第 3 步：逐个 upstream_id 去主站集合查其接收侧降级链，建立 id → 主站日志组 映射。
	// 查不到 / 出错的记为占位或 errors，不阻断整体。
	groups, groupErrs := h.fetchUpstreamGroups(r, upstreamIDs, upStart, upEnd)
	errs = append(errs, groupErrs...)

	// 第 4 步：以本站重试链为骨架组装嵌套流向，主站组挂在对应发起节点之后。
	nodes := assembleTrace(localRows, upstreamIDs, groups, station, currentID)

	if len(errs) == 0 {
		errs = nil
	}
	writeJSON(w, http.StatusOK, TraceResult{Nodes: nodes, Errors: errs})
}

// sortLogRows 按 created_at 升序、同刻按 id 升序排一站内的日志行（发起/降级顺序稳定）。
func sortLogRows(rows []upstream.LogRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].CreatedAt != rows[j].CreatedAt {
			return rows[i].CreatedAt < rows[j].CreatedAt
		}
		return rows[i].ID < rows[j].ID
	})
}

// collectUpstreamIDs 按出现顺序收集本站日志里非空的 upstream_request_id（去重、保序）。
// fallback 是当前点开日志自带的 upstream_request_id，本站无数据时兜底纳入。
func collectUpstreamIDs(localRows []upstream.LogRow, fallback string) []string {
	seen := make(map[string]struct{})
	ids := make([]string, 0, 4)
	add := func(id string) {
		if id == "" {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	for _, lg := range localRows {
		add(lg.UpstreamRequestID)
	}
	add(fallback)
	return ids
}

// traceGroup 是一个上游 id 在主站命中的接收侧降级链 + 命中主站信息。
type traceGroup struct {
	station StationInfo       // 命中的主站
	rows    []upstream.LogRow // 该主站内按时间排好的降级日志（渠道1→2→3…）
}

// fetchUpstreamGroups 为每个 upstream_id 在主站集合内检索接收侧日志，返回 id → 命中组。
// 命中即停（一个上游 id 只属于一个主站）。查询出错记入 errs；某 id 全主站都查不到时无对应组，
// 由 assembleTrace 用占位友好提示。groups 不含全局状态，随返回值传递，天然并发安全。
func (h *Handler) fetchUpstreamGroups(r *http.Request, upstreamIDs []string, startSec, endSec int64) (map[string]traceGroup, []TraceError) {
	groups := make(map[string]traceGroup, len(upstreamIDs))
	errs := make([]TraceError, 0)
	if h.mainStations == nil {
		return groups, errs
	}
	mains := h.mainStations()
	for _, uid := range upstreamIDs {
		for _, ms := range mains {
			up := h.traceUpstream(ms.ID)
			if up == nil {
				continue
			}
			rows, _, err := up.LogList(r.Context(), upstream.LogFilter{
				RequestID: uid,
				StartSec:  startSec,
				EndSec:    endSec,
			}, 1, maxPageSize)
			if err != nil {
				errs = append(errs, TraceError{StationID: ms.ID, StationName: ms.Name, Source: TraceKindMain, Message: traceErrMsg(err)})
				continue
			}
			if len(rows) > 0 {
				sortLogRows(rows)
				groups[uid] = traceGroup{station: ms, rows: rows}
				break // 命中即停
			}
		}
	}
	return groups, errs
}

// assembleTrace 以本站重试链为骨架组装嵌套流向：
// 每条业务站日志(local, depth=0)之后，紧跟其 upstream_request_id 对应的主站降级组(main, depth=1)；
// 组缺失则放一个 missing 占位（友好提示，不报错）。无本站数据时退化为仅展示主站组。
func assembleTrace(localRows []upstream.LogRow, upstreamIDs []string,
	groups map[string]traceGroup, localStation string, currentID int64) []TraceNode {

	nodes := make([]TraceNode, 0, len(localRows)*2+1)
	emitted := make(map[string]bool) // 已挂载过的 upstream_id，避免重复挂

	appendMainGroup := func(uid string) {
		if uid == "" || emitted[uid] {
			return
		}
		emitted[uid] = true
		g, ok := groups[uid]
		if !ok || len(g.rows) == 0 {
			// 友好占位：该次发起对应的上游日志未取到。
			nodes = append(nodes, TraceNode{
				Kind: TraceKindMissing, Source: TraceKindMain, Depth: 1,
				GroupUpstreamID: uid,
				Note:            "上游日志未获取（可能已清理、对应主站未在站点管理标记为「主站」，或查询超时）",
			})
			return
		}
		for _, lg := range g.rows {
			nodes = append(nodes, newTraceNode(lg, g.station.ID, g.station.Name, TraceKindMain, 1, uid, 0))
		}
	}

	if len(localRows) > 0 {
		for _, lg := range localRows {
			nodes = append(nodes, newTraceNode(lg, localStation, localStation, TraceKindLocal, 0, lg.UpstreamRequestID, currentID))
			appendMainGroup(lg.UpstreamRequestID)
		}
	} else {
		// 无本站链路：仅按收集到的上游 id 顺序展示主站组。
		for _, uid := range upstreamIDs {
			appendMainGroup(uid)
		}
	}
	return nodes
}

// newTraceNode 由一条日志行构造链路节点。currentID!=0 且匹配的 local 节点标记为当前。
func newTraceNode(lg upstream.LogRow, stationID, stationName, kind string, depth int, groupUID string, currentID int64) TraceNode {
	return TraceNode{
		LogView: LogView{
			ID: lg.ID, Type: lg.Type, TypeName: logTypeName(lg.Type), CreatedAt: lg.CreatedAt,
			ChannelID: lg.ChannelID, ChannelName: lg.ChannelName, Username: lg.Username,
			TokenName: lg.TokenName, TokenID: lg.TokenID, ModelName: lg.ModelName,
			Quota: lg.Quota, PromptTokens: lg.PromptTokens, CompletionTokens: lg.CompletionTokens,
			UseTime: lg.UseTime, IsStream: lg.IsStream, Group: lg.Group, IP: lg.IP,
			RequestID: lg.RequestID, UpstreamRequestID: lg.UpstreamRequestID,
			Content: lg.Content, Other: lg.Other, ParsedOther: parseOther(lg.Other),
		},
		StationID: stationID, StationName: stationName, Source: kind, Kind: kind, Depth: depth,
		GroupUpstreamID: groupUID,
		IsCurrent:       currentID != 0 && lg.ID == currentID && kind == TraceKindLocal,
	}
}

// traceErrMsg 从上游错误里提取可读信息，供 TraceError.Message。
func traceErrMsg(err error) string {
	if ue, ok := err.(*upstream.UpstreamError); ok {
		return ue.Msg
	}
	return err.Error()
}

// parseOther 把官方 Other JSON 文本解析为 map，供前端结构化渲染倍率/管理员信息。
// 解析失败或空返回 nil（omitempty 时不下发），前端按无数据兜底。
func parseOther(s string) map[string]any {
	if s == "" {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		return nil
	}
	return m
}

// Stat GET /f/logaggr/api/stat?station=cn&type=&...
// 代理官方 GET /api/log/stat，返回额度/耗时/首字/RPM/TPM/错误码分布聚合。
func (h *Handler) Stat(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	atoi := func(k string) int { n, _ := strconv.Atoi(q.Get(k)); return n }
	atoi64 := func(k string) int64 { n, _ := strconv.ParseInt(q.Get(k), 10, 64); return n }

	f := upstream.LogFilter{
		Type:         atoi("type"),
		StartSec:     atoi64("start_timestamp"),
		EndSec:       atoi64("end_timestamp"),
		Username:     q.Get("username"),
		TokenName:    q.Get("token_name"),
		ModelName:    q.Get("model_name"),
		ChannelID:    atoi("channel"),
		Group:        q.Get("group"),
		StreamStatus: q.Get("stream_status"),
	}

	up := h.resolveUpstream(w, q.Get("station"))
	if up == nil {
		return
	}
	stat, err := up.LogStat(r.Context(), f)
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, stat)
}

// Currency GET /f/logaggr/api/currency?station=xxx
// 代理主站 GET /api/status 的计费展示配置，供前端把额度 quota 换算成人民币。
func (h *Handler) Currency(w http.ResponseWriter, r *http.Request) {
	up := h.resolveUpstream(w, r.URL.Query().Get("station"))
	if up == nil {
		return
	}
	cfg, err := up.CurrencyConfig(r.Context())
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeUpstreamErr(w http.ResponseWriter, err error) {
	if ue, ok := err.(*upstream.UpstreamError); ok {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": ue.Msg, "code": ue.Code, "station": ue.Station})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
}

// resolveUpstream 按 station 取上游客户端；station 无效（工厂返回 nil）时写 502 并返回 nil。
// 调用方必须在返回 nil 时立即 return，避免对 nil 上游解引用导致 panic。
func (h *Handler) resolveUpstream(w http.ResponseWriter, station string) upstream.Upstream {
	up := h.upstream(station)
	if up == nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{
			"error":   "station not found or not configured",
			"code":    "invalid_station",
			"station": station,
		})
		return nil
	}
	return up
}
