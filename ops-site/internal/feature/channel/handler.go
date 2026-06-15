package channel

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// Handler 持有按 station 取上游客户端的工厂。模块不持有 SK。
type Handler struct {
	upstream func(stationID string) upstream.Upstream
}

// New 构造 channel handler。
func New(up func(stationID string) upstream.Upstream) *Handler {
	return &Handler{upstream: up}
}

// List GET /f/channel/api/list?station=cn&window=3h
// 合并 channels_list_all 列表 + report.error_count_by_channel 错误数（秒级时间窗）。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	station := r.URL.Query().Get("station")
	up := h.upstream(station)
	ctx := r.Context()

	// 1) 渠道列表
	listRes, err := up.SQLExec(ctx, "channels_list_all", map[string]any{"limit": 1000})
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}

	// 2) 错误数（按时间窗，秒级 from_sec = now - 窗口秒数；铁律：绝不用 UnixMilli）
	win := r.URL.Query().Get("window")
	secs, ok := windowSeconds[win]
	if !ok {
		secs = 10800 // 默认 3h
	}
	fromSec := time.Now().Unix() - secs
	errRes, err := up.SQLExec(ctx, "report.error_count_by_channel", map[string]any{
		"from_sec": fromSec, "limit": 2000,
	})
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	errByChannel := map[int]int64{}
	for _, row := range errRes.Rows {
		if len(row) < 2 {
			continue
		}
		errByChannel[toInt(row[0])] = toInt64(row[1])
	}

	// 3) 合并
	views := make([]ChannelView, 0, len(listRes.Rows))
	for _, row := range listRes.Rows {
		if len(row) < 6 {
			continue
		}
		id := toInt(row[0])
		views = append(views, ChannelView{
			ID:         id,
			Name:       toStr(row[1]),
			Type:       toInt(row[2]),
			StatusRaw:  toInt(row[3]),
			Status:     statusLabel(toInt(row[3])),
			BaseURL:    toStr(row[4]),
			Models:     toStr(row[5]),
			ErrorCount: errByChannel[id],
		})
	}
	writeJSON(w, http.StatusOK, views)
}

// 类型转换辅助（SQLResult.Rows 是 []any，driver 可能返回 int64/float64/[]byte）。
func toInt(v any) int { return int(toInt64(v)) }
func toInt64(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	case []byte:
		i, _ := strconv.ParseInt(string(n), 10, 64)
		return i
	case string:
		i, _ := strconv.ParseInt(n, 10, 64)
		return i
	}
	return 0
}
func toStr(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case []byte:
		return string(s)
	}
	return ""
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
