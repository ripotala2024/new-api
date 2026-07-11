package channel

import (
	"encoding/json"
	"net/http"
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

// errLogLimit 是错误数聚合单次拉取的错误日志上限。
// 24h 窗口内错误日志一般远小于此；到顶只影响计数精度，不影响页面可用性。
const errLogLimit = 5000

// List GET /f/channel/api/list?station=cn&window=3h
// 渠道列表走官方 GET /api/channel/（ChannelList）；错误数走官方 GET /api/log/?type=5
// （ErrorLogList），后端按 channel_id 聚合。全程官方 REST，sql-exec 禁用也可用。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	station := r.URL.Query().Get("station")
	up := h.upstream(station)
	ctx := r.Context()

	// 1) 渠道列表（官方 REST API）
	channels, err := up.ChannelList(ctx)
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}

	// 2) 错误数：拉时间窗内全站错误日志（channelID=0），后端按渠道计数。
	//    秒级 from_sec = now - 窗口秒数（铁律：绝不用 UnixMilli）。
	win := r.URL.Query().Get("window")
	secs, ok := windowSeconds[win]
	if !ok {
		secs = 10800 // 默认 3h
	}
	fromSec := time.Now().Unix() - secs
	errByChannel := map[int]int64{}
	logs, logErr := up.ErrorLogList(ctx, 0, fromSec, errLogLimit)
	if logErr != nil {
		// 错误数是辅助数据：拉取失败不该让整个渠道列表打不开。
		// 降级：错误数留空（0），通过响应头告知前端展示降级提示。
		w.Header().Set("X-Ops-Degraded", "error_count")
	} else {
		for _, lg := range logs {
			errByChannel[int(lg.ChannelID)]++
		}
	}

	// 3) 合并
	views := make([]ChannelView, 0, len(channels))
	for _, ch := range channels {
		views = append(views, ChannelView{
			ID:         ch.ID,
			Name:       ch.Name,
			Type:       ch.Type,
			TypeName:   typeName(ch.Type),
			StatusRaw:  ch.Status,
			Status:     statusLabel(ch.Status),
			BaseURL:    ch.BaseURL,
			Models:     ch.Models,
			Priority:   ch.Priority,
			ErrorCount: errByChannel[ch.ID],
		})
	}
	writeJSON(w, http.StatusOK, views)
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
