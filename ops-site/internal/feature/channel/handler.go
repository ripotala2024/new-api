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
	errByChannel := map[int]int64{}
	errDegraded := ""
	errRes, errErr := up.SQLExec(ctx, "report.error_count_by_channel", map[string]any{
		"from_sec": fromSec, "limit": 2000,
	})
	if errErr != nil {
		// 错误数是辅助数据：查询失败不该让整个渠道列表打不开。
		// 降级：错误数留空（0），通过响应头告知前端展示降级提示。
		errDegraded = upstreamErrMsg(errErr)
	} else {
		for _, row := range errRes.Rows {
			if len(row) < 2 {
				continue
			}
			errByChannel[toInt(row[0])] = toInt64(row[1])
		}
	}

	// 3) 合并
	views := make([]ChannelView, 0, len(listRes.Rows))
	for _, row := range listRes.Rows {
		if len(row) < 6 {
			continue
		}
		id := toInt(row[0])
		view := ChannelView{
			ID:         id,
			Name:       toStr(row[1]),
			Type:       toInt(row[2]),
			TypeName:   typeName(toInt(row[2])),
			StatusRaw:  toInt(row[3]),
			Status:     statusLabel(toInt(row[3])),
			BaseURL:    toStr(row[4]),
			Models:     toStr(row[5]),
			ErrorCount: errByChannel[id],
		}
		if len(row) >= 7 {
			view.Priority = toInt64(row[6])
		}
		views = append(views, view)
	}
	if errDegraded != "" {
		w.Header().Set("X-Ops-Degraded", "error_count")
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

// upstreamErrMsg 提取上游错误的简短描述，用于降级日志/标记。
func upstreamErrMsg(err error) string {
	if ue, ok := err.(*upstream.UpstreamError); ok {
		return ue.Code + ": " + ue.Msg
	}
	return err.Error()
}

// idReq 是禁用/恢复请求体。
type idReq struct {
	ID int `json:"id"`
}

// Disable POST /f/channel/api/disable?station=cn  body {id}
func (h *Handler) Disable(w http.ResponseWriter, r *http.Request) {
	h.setStatus(w, r, false)
}

// Enable POST /f/channel/api/enable?station=cn  body {id}
func (h *Handler) Enable(w http.ResponseWriter, r *http.Request) {
	h.setStatus(w, r, true)
}

// setStatus 经 adminREST 切换渠道启用状态：enable→status=1，disable→status=2。
func (h *Handler) setStatus(w http.ResponseWriter, r *http.Request, enable bool) {
	var body idReq
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}
	up := h.upstream(r.URL.Query().Get("station"))
	var err error
	if enable {
		err = up.EnableChannel(r.Context(), body.ID)
	} else {
		err = up.DisableChannel(r.Context(), body.ID)
	}
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": body.ID})
}
