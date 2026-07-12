package logaggr

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// Handler 持有按 station 取上游客户端的工厂。模块不持有 SK。
type Handler struct {
	upstream func(stationID string) upstream.Upstream
}

// New 构造 logaggr handler。
func New(up func(stationID string) upstream.Upstream) *Handler {
	return &Handler{upstream: up}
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
