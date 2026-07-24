package logaggr

import (
	"encoding/json"
	"net/http"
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
	upstream func(stationID string) upstream.Upstream
	// mainStations 返回被标记为主站的站点集合，供 /api/trace 跨站检索上游请求 ID。
	// 可为 nil（未注入时链路仅做当前站 request_id 检索，不跨站）。
	mainStations func() []StationInfo
}

// New 构造 logaggr handler。
func New(up func(stationID string) upstream.Upstream) *Handler {
	return &Handler{upstream: up}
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

// Trace GET /f/logaggr/api/trace?station=cn&request_id=xxx&upstream_request_id=yyy&id=123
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

	if requestID == "" && upstreamRequestID == "" {
		writeJSON(w, http.StatusOK, TraceResult{Nodes: []TraceNode{}})
		return
	}

	nodes := make([]TraceNode, 0, 8)
	errs := make([]TraceError, 0)
	seen := make(map[int64]struct{}) // 按日志 id 去重（同站重复命中）

	// 本站链路：用 request_id 在当前站查全类型日志。
	if requestID != "" {
		up := h.resolveUpstream(w, station)
		if up == nil {
			return // resolveUpstream 已写 502
		}
		rows, _, err := up.LogList(r.Context(), upstream.LogFilter{RequestID: requestID}, 1, maxPageSize)
		if err != nil {
			errs = append(errs, TraceError{StationID: station, Source: "local", Message: traceErrMsg(err)})
		} else {
			nodes = appendTraceNodes(nodes, seen, rows, station, station, "local", currentID)
		}
	}

	// 上游链路：把 upstream_request_id 当作主站的 request_id，在主站集合内逐个检索。
	if upstreamRequestID != "" && h.mainStations != nil {
		for _, ms := range h.mainStations() {
			up := h.upstream(ms.ID)
			if up == nil {
				continue
			}
			rows, _, err := up.LogList(r.Context(), upstream.LogFilter{RequestID: upstreamRequestID}, 1, maxPageSize)
			if err != nil {
				errs = append(errs, TraceError{StationID: ms.ID, Source: "main", Message: traceErrMsg(err)})
				continue
			}
			nodes = appendTraceNodes(nodes, seen, rows, ms.ID, ms.Name, "main", currentID)
		}
	}

	sortTraceNodes(nodes)
	if len(errs) == 0 {
		errs = nil
	}
	writeJSON(w, http.StatusOK, TraceResult{Nodes: nodes, Errors: errs})
}

// appendTraceNodes 把一站返回的日志行转成链路节点追加进 nodes，按日志 id 去重。
func appendTraceNodes(nodes []TraceNode, seen map[int64]struct{}, rows []upstream.LogRow,
	stationID, stationName, source string, currentID int64) []TraceNode {
	for _, lg := range rows {
		if _, dup := seen[lg.ID]; dup {
			continue
		}
		seen[lg.ID] = struct{}{}
		nodes = append(nodes, TraceNode{
			LogView: LogView{
				ID: lg.ID, Type: lg.Type, TypeName: logTypeName(lg.Type), CreatedAt: lg.CreatedAt,
				ChannelID: lg.ChannelID, ChannelName: lg.ChannelName, Username: lg.Username,
				TokenName: lg.TokenName, TokenID: lg.TokenID, ModelName: lg.ModelName,
				Quota: lg.Quota, PromptTokens: lg.PromptTokens, CompletionTokens: lg.CompletionTokens,
				UseTime: lg.UseTime, IsStream: lg.IsStream, Group: lg.Group, IP: lg.IP,
				RequestID: lg.RequestID, UpstreamRequestID: lg.UpstreamRequestID,
				Content: lg.Content, Other: lg.Other, ParsedOther: parseOther(lg.Other),
			},
			StationID: stationID, StationName: stationName, Source: source,
			IsCurrent: currentID != 0 && lg.ID == currentID && source == "local",
		})
	}
	return nodes
}

// sortTraceNodes 按 created_at 升序排；同刻按 id 升序，保证链路顺序稳定。
func sortTraceNodes(nodes []TraceNode) {
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].CreatedAt != nodes[j].CreatedAt {
			return nodes[i].CreatedAt < nodes[j].CreatedAt
		}
		return nodes[i].ID < nodes[j].ID
	})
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
