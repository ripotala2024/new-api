package channel

import (
	"context"
	"encoding/json"
	"math"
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

// channelCountsTemplate 按渠道聚合 calls(type=2)+errors(type=5) 的主站模板。
// 复用主站 dashboard.rank_by_channel（出参 dim_id/dim_name/calls/quota/tokens/errors），
// 仅取 dim_id→channel_id、calls、errors 三列。
const channelCountsTemplate = "dashboard.rank_by_channel"

// channelCount 是单渠道在窗口内的成功调用数与错误数。
type channelCount struct {
	success int64
	errors  int64
}

// List GET /f/channel/api/list?station=cn&window=3h
// 渠道列表走官方 GET /api/channel/（ChannelList）。成功数/错误数优先走 SQL 聚合模板
// dashboard.rank_by_channel（一次拿齐 calls+errors，可算错误率）；SQL 不可用时降级为
// 官方 GET /api/log/?type=5（ErrorLogList）按渠道计错误数，成功数/错误率标记为未知(-1)。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	station := r.URL.Query().Get("station")
	up := h.resolveUpstream(w, station)
	if up == nil {
		return
	}
	ctx := r.Context()

	// 1) 渠道列表（官方 REST API）
	channels, err := up.ChannelList(ctx)
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}

	// 2) 窗口秒数 → from_sec（铁律：绝不用 UnixMilli）。
	win := r.URL.Query().Get("window")
	secs, ok := windowSeconds[win]
	if !ok {
		secs = 10800 // 默认 3h
	}
	toSec := time.Now().Unix()
	fromSec := toSec - secs

	// 3) 优先 SQL 聚合拿 calls+errors；失败降级到 REST 仅错误数。
	counts, sqlOK := h.aggregateCounts(ctx, up, fromSec, toSec)
	if !sqlOK {
		w.Header().Set("X-Ops-Degraded", "success_count")
		counts = h.errorCountsViaREST(ctx, up, fromSec, w)
	}

	// 4) 合并
	views := make([]ChannelView, 0, len(channels))
	for _, ch := range channels {
		v := ChannelView{
			ID:         ch.ID,
			Name:       ch.Name,
			Type:       ch.Type,
			TypeName:   typeName(ch.Type),
			StatusRaw:  ch.Status,
			Status:     statusLabel(ch.Status),
			BaseURL:    ch.BaseURL,
			Models:     ch.Models,
			Group:      ch.Group,
			Priority:   ch.Priority,
			ErrorCount: counts[ch.ID].errors,
		}
		if sqlOK {
			v.SuccessCount = counts[ch.ID].success
			v.ErrorRate = errorRate(counts[ch.ID].success, counts[ch.ID].errors)
		} else {
			// 降级：成功数/错误率未知。
			v.SuccessCount = -1
			v.ErrorRate = -1
		}
		views = append(views, v)
	}
	writeJSON(w, http.StatusOK, views)
}

// aggregateCounts 走 SQL 模板一次拉齐按渠道的 calls+errors；SQL 不可用/失败返回 ok=false。
func (h *Handler) aggregateCounts(ctx context.Context, up upstream.Upstream, fromSec, toSec int64) (map[int]channelCount, bool) {
	res, err := up.SQLExec(ctx, channelCountsTemplate, map[string]any{
		"from_sec": fromSec, "to_sec": toSec, "n": 100,
	})
	if err != nil {
		return nil, false
	}
	idx := map[string]int{}
	for i, c := range res.Columns {
		idx[c] = i
	}
	di, ci, ei := idx["dim_id"], idx["calls"], idx["errors"]
	out := make(map[int]channelCount, len(res.Rows))
	for _, row := range res.Rows {
		if di >= len(row) || ci >= len(row) || ei >= len(row) {
			continue
		}
		out[int(sqlInt64(row[di]))] = channelCount{
			success: sqlInt64(row[ci]),
			errors:  sqlInt64(row[ei]),
		}
	}
	return out, true
}

// errorCountsViaREST 降级路径：拉窗口内全站错误日志（channelID=0）按渠道计数。
// 拉取失败时追加 error_count 降级标记，返回空计数（错误数显示 0）。
func (h *Handler) errorCountsViaREST(ctx context.Context, up upstream.Upstream, fromSec int64, w http.ResponseWriter) map[int]channelCount {
	out := map[int]channelCount{}
	logs, logErr := up.ErrorLogList(ctx, 0, fromSec, errLogLimit)
	if logErr != nil {
		w.Header().Set("X-Ops-Degraded", "error_count")
		return out
	}
	for _, lg := range logs {
		cid := int(lg.ChannelID)
		out[cid] = channelCount{success: -1, errors: out[cid].errors + 1}
	}
	return out
}

// errorRate 计算错误率百分比 = errors/(success+errors)*100，保留一位小数；分母为 0 返回 0。
func errorRate(success, errors int64) float64 {
	total := success + errors
	if total <= 0 {
		return 0
	}
	rate := float64(errors) / float64(total) * 100
	return math.Round(rate*10) / 10
}

// sqlInt64 把 SQLResult 单元格（driver 可能回 int64/float64/[]byte/string）转 int64。
func sqlInt64(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	case []byte:
		return parseInt64(n)
	case string:
		return parseInt64([]byte(n))
	default:
		return 0
	}
}

// parseInt64 解析可能带前导符号的十进制整数字节串，遇非数字截断（容忍 driver 返回文本数值）。
func parseInt64(b []byte) int64 {
	var n int64
	neg := false
	for i, c := range b {
		if i == 0 && c == '-' {
			neg = true
			continue
		}
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int64(c-'0')
	}
	if neg {
		return -n
	}
	return n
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
	up := h.resolveUpstream(w, r.URL.Query().Get("station"))
	if up == nil {
		return
	}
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
