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

	up := h.upstream(q.Get("station"))
	rows, total, err := up.LogList(r.Context(), f, page, pageSize)
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}

	items := make([]LogView, 0, len(rows))
	for _, lg := range rows {
		items = append(items, LogView{
			ID: lg.ID, Type: lg.Type, TypeName: logTypeName(lg.Type), CreatedAt: lg.CreatedAt, ChannelID: lg.ChannelID,
			ChannelName: lg.ChannelName, Username: lg.Username,
			ModelName: lg.ModelName, Content: lg.Content, Other: lg.Other,
		})
	}
	writeJSON(w, http.StatusOK, QueryResult{Items: items, Total: total, Page: page, PageSize: pageSize})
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
