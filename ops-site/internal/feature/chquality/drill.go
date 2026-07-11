package chquality

import (
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// logTrendWindowSec 是 ChannelLogs 默认回看窗口（24h）。
const logTrendWindowSec = int64(24 * 3600)

// pathID 解析路由 {id} 为 int64。
func pathID(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PathValue("id"), 10, 64)
}

// ChannelEvents GET /api/channel/{id}/events 读 logdegrade 降级事件（最近 50 条）。
func (h *Handler) ChannelEvents(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		http.Error(w, "invalid channel id", http.StatusBadRequest)
		return
	}
	events, err := h.ev.ByChannel(r.Context(), id, defaultEventLimit)
	if err != nil {
		http.Error(w, "read events failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	if events == nil {
		events = []ChannelEvent{}
	}
	writeJSON(w, events)
}

// ChannelTrend GET /api/channel/{id}/trend?range=&from=&to= 读 dashboard 该渠道按天错误率序列。
func (h *Handler) ChannelTrend(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		http.Error(w, "invalid channel id", http.StatusBadRequest)
		return
	}
	from, to := h.rangeFromReq(r)
	pts, err := h.dash.DailyByChannelID(r.Context(), id, from, to)
	if err != nil {
		http.Error(w, "read trend failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	if pts == nil {
		pts = []TrendPoint{}
	}
	writeJSON(w, pts)
}

// ChannelLogs GET /api/channel/{id}/logs?n= 实时查主站最近错误日志（按渠道过滤，走官方 GET /api/log/?type=5）。
// 上游不可用或出错时返回 502 局部降级提示，不影响其它端点。
func (h *Handler) ChannelLogs(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		http.Error(w, "invalid channel id", http.StatusBadRequest)
		return
	}
	if h.up == nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}
	n := defaultLogN
	if v, e := strconv.Atoi(r.URL.Query().Get("n")); e == nil && v > 0 {
		if v > maxLogN {
			v = maxLogN
		}
		n = v
	}
	rows, err := h.up.ErrorLogList(r.Context(), int(id), h.nowSec()-logTrendWindowSec, n)
	if err != nil {
		http.Error(w, "read logs failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, logRowsToMaps(rows))
}

// logRowsToMaps 把 []LogRow 转 []map，键名与前端读取一致（other→status_code、model_name、content、created_at）。
func logRowsToMaps(rows []upstream.LogRow) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, map[string]any{
			"id":         r.ID,
			"created_at": r.CreatedAt,
			"channel_id": r.ChannelID,
			"model_name": r.ModelName,
			"content":    r.Content,
			"other":      r.Other,
		})
	}
	return out
}
