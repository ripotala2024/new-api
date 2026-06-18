package chquality

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/dashboard"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/logdegrade"
	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

const (
	dailyRetainSec    = int64(180 * 86400) // 与 dashboard 天表保留期对齐（默认 180 天）
	highRiskThreshold = 0.10               // 错误率 ≥ 10% 视为高风险
	healthyThreshold  = 0.01               // 错误率 < 1% 视为健康
	defaultLogN       = 100                // 日志钻取默认条数
	maxLogN           = 1000
	defaultEventLimit = 50
)

// Handler 渠道质量中心 HTTP 处理器。依赖经构造注入，便于测试替换。
type Handler struct {
	dash *DashboardReader
	ev   *EventReader
	up   upstream.Upstream
	now  func() int64
}

// NewHandler 从 Deps 解析 dashboard/logdegrade 本地库 + 默认站上游。
func NewHandler(deps shell.Deps) *Handler {
	var dashDB, ldDB *sql.DB
	if deps.LocalDB != nil {
		dashDB = deps.LocalDB(dashboard.NS)
		ldDB = deps.LocalDB(logdegrade.NS)
	}
	var up upstream.Upstream
	if deps.Stations != nil && deps.Upstream != nil {
		up = deps.Upstream(deps.Stations.Default().ID)
	}
	return &Handler{
		dash: NewDashboardReader(dashDB),
		ev:   NewEventReader(ldDB),
		up:   up,
		now:  func() int64 { return time.Now().Unix() },
	}
}

func (h *Handler) nowSec() int64 {
	if h.now != nil {
		return h.now()
	}
	return time.Now().Unix()
}

// rangeFromReq 解析 range/from/to 查询参数为 [from,to)。
func (h *Handler) rangeFromReq(r *http.Request) (int64, int64) {
	q := r.URL.Query()
	cf, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	ct, _ := strconv.ParseInt(q.Get("to"), 10, 64)
	return parseRange(q.Get("range"), cf, ct, h.nowSec())
}

// aggregate 按数据源拉 [from,to) 的 cid→{calls,errors}，并返回所用源。
func (h *Handler) aggregate(ctx context.Context, from, to int64) (map[int64][2]int64, string, error) {
	src := chooseSource(from, to, h.nowSec(), dailyRetainSec)
	if src == sourceLocal {
		m, err := h.dash.AggregateDailyByChannel(ctx, from, to)
		return m, sourceLocal, err
	}
	// 回源：复用 dashboard 同模板聚合（只取计数）。
	m := map[int64][2]int64{}
	if h.up == nil {
		return m, sourceRemote, nil
	}
	counts, err := dashboard.AggregateChannelCounts(ctx, h.up, from, to)
	if err != nil {
		return nil, sourceRemote, err
	}
	for _, c := range counts {
		m[c.ChannelID] = [2]int64{c.Calls, c.Errors}
	}
	return m, sourceRemote, nil
}

// buildRates 把聚合 map 转排行行并按错误率降序（同率按渠道 id 升序，稳定）。
func buildRates(m map[int64][2]int64) []ChannelRate {
	rows := make([]ChannelRate, 0, len(m))
	for cid, v := range m {
		rows = append(rows, ChannelRate{
			ChannelID: cid, Calls: v[0], Errors: v[1], ErrorRate: errorRate(v[1], v[0]),
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].ErrorRate != rows[j].ErrorRate {
			return rows[i].ErrorRate > rows[j].ErrorRate
		}
		return rows[i].ChannelID < rows[j].ChannelID
	})
	return rows
}

// Rank GET /api/rank?range=&from=&to= 返回错误率排行。
func (h *Handler) Rank(w http.ResponseWriter, r *http.Request) {
	from, to := h.rangeFromReq(r)
	m, src, err := h.aggregate(r.Context(), from, to)
	if err != nil {
		http.Error(w, "aggregate failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, rankResp{Source: src, Rows: buildRates(m)})
}

// KPI GET /api/kpi 复用排行聚合，算平均错误率 + 高风险/健康渠道数。
func (h *Handler) KPI(w http.ResponseWriter, r *http.Request) {
	from, to := h.rangeFromReq(r)
	m, src, err := h.aggregate(r.Context(), from, to)
	if err != nil {
		http.Error(w, "aggregate failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	rows := buildRates(m)
	resp := kpiResp{Source: src}
	var sum float64
	for _, row := range rows {
		sum += row.ErrorRate
		if row.ErrorRate >= highRiskThreshold {
			resp.HighRisk++
		}
		if row.ErrorRate < healthyThreshold {
			resp.Healthy++
		}
	}
	if len(rows) > 0 {
		resp.AvgErrorRate = sum / float64(len(rows))
	}
	writeJSON(w, resp)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

// 钻取端点（Task 2.4 实现）。
func (h *Handler) ChannelLogs(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "not implemented", http.StatusNotImplemented)
}
func (h *Handler) ChannelTrend(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "not implemented", http.StatusNotImplemented)
}
func (h *Handler) ChannelEvents(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "not implemented", http.StatusNotImplemented)
}
