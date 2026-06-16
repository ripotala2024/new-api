package dashboard

import (
	"context"
	"strconv"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// quotaPerUnit 与主站 common.QuotaPerUnit 一致：quota / 500000 = USD。
const quotaPerUnit = 500000.0

// dimTemplates 维度 → SQL 模板名映射。
var dimTemplates = map[string]string{
	"channel": "dashboard.rank_by_channel",
	"user":    "dashboard.rank_by_user",
	"token":   "dashboard.rank_by_token",
	"model":   "dashboard.rank_by_model",
}

// timeRange 是一个秒级左闭右开时间窗 [From, To)。
type timeRange struct {
	From int64
	To   int64
}

func (r timeRange) span() int64 { return r.To - r.From }

// prev 返回紧邻的上一周期 [From-span, From)，用于环比。
func (r timeRange) prev() timeRange {
	d := r.span()
	return timeRange{From: r.From - d, To: r.From}
}

// parseRange 把 range 关键字解析为秒级时间窗。
// today=当天0点→now；7d/30d=now-N天→now。未知值回退 today。
func parseRange(key string, now int64) timeRange {
	switch key {
	case "7d":
		return timeRange{From: now - 7*86400, To: now}
	case "30d":
		return timeRange{From: now - 30*86400, To: now}
	case "today":
		fallthrough
	default:
		return timeRange{From: now - (now % 86400), To: now}
	}
}

// KPIValues 是一段时间窗的原始聚合值。
type KPIValues struct {
	Calls    int64   `json:"calls"`
	Quota    int64   `json:"quota"`
	QuotaUSD float64 `json:"quota_usd"`
	Tokens   int64   `json:"tokens"`
	Errors   int64   `json:"errors"`
}

// KPIResult 是 KPI 端点返回：当期 + 上期 + 环比 + 成功率。
type KPIResult struct {
	KPIValues
	SuccessRate float64            `json:"success_rate"` // calls/(calls+errors)，0~1
	Prev        KPIValues          `json:"prev"`
	Delta       map[string]float64 `json:"delta"`
}

// fetchKPI 调 dashboard.kpi_summary 取一段窗口的聚合值。
func fetchKPI(ctx context.Context, up upstream.Upstream, r timeRange, userID int64) (KPIValues, error) {
	res, err := up.SQLExec(ctx, "dashboard.kpi_summary", map[string]any{
		"from_sec": r.From, "to_sec": r.To, "user_id": userID,
	})
	if err != nil {
		return KPIValues{}, err
	}
	var v KPIValues
	if len(res.Rows) > 0 {
		row := res.Rows[0]
		idx := colIndex(res.Columns)
		v.Calls = toInt64(cell(row, idx, "calls"))
		v.Quota = toInt64(cell(row, idx, "quota"))
		v.Tokens = toInt64(cell(row, idx, "prompt_tokens")) + toInt64(cell(row, idx, "completion_tokens"))
		v.Errors = toInt64(cell(row, idx, "errors"))
	}
	v.QuotaUSD = float64(v.Quota) / quotaPerUnit
	return v, nil
}

// KPI 聚合当期 + 上期，算成功率与环比。
func KPI(ctx context.Context, up upstream.Upstream, r timeRange, userID int64) (KPIResult, error) {
	cur, err := fetchKPI(ctx, up, r, userID)
	if err != nil {
		return KPIResult{}, err
	}
	prev, err := fetchKPI(ctx, up, r.prev(), userID)
	if err != nil {
		return KPIResult{}, err
	}
	out := KPIResult{KPIValues: cur, Prev: prev}
	if total := cur.Calls + cur.Errors; total > 0 {
		out.SuccessRate = float64(cur.Calls) / float64(total)
	}
	out.Delta = map[string]float64{
		"calls":  pctDelta(float64(cur.Calls), float64(prev.Calls)),
		"quota":  pctDelta(float64(cur.Quota), float64(prev.Quota)),
		"tokens": pctDelta(float64(cur.Tokens), float64(prev.Tokens)),
		"errors": pctDelta(float64(cur.Errors), float64(prev.Errors)),
	}
	return out, nil
}

// pctDelta 计算 (cur-prev)/prev 的百分比。prev=0：cur>0 返回 100，否则 0。
func pctDelta(cur, prev float64) float64 {
	if prev == 0 {
		if cur > 0 {
			return 100
		}
		return 0
	}
	return (cur - prev) / prev * 100
}

// RankRow 是一行维度排行（四指标全列）。
type RankRow struct {
	DimID    string  `json:"dim_id"`
	DimName  string  `json:"dim_name"`
	Calls    int64   `json:"calls"`
	Quota    int64   `json:"quota"`
	QuotaUSD float64 `json:"quota_usd"`
	Tokens   int64   `json:"tokens"`
	Errors   int64   `json:"errors"`
}

// Rank 按维度取排行。channel 维度用 channels_list_all 补 dim_name。
func Rank(ctx context.Context, up upstream.Upstream, dim string, r timeRange, userID int64, n int) ([]RankRow, string, error) {
	tpl, ok := dimTemplates[dim]
	if !ok {
		dim, tpl = "channel", dimTemplates["channel"]
	}
	res, err := up.SQLExec(ctx, tpl, map[string]any{
		"from_sec": r.From, "to_sec": r.To, "user_id": userID, "n": n,
	})
	if err != nil {
		return nil, dim, err
	}
	idx := colIndex(res.Columns)
	rows := make([]RankRow, 0, len(res.Rows))
	for _, row := range res.Rows {
		rr := RankRow{
			DimName: toStr(cell(row, idx, "dim_name")),
			Calls:   toInt64(cell(row, idx, "calls")),
			Quota:   toInt64(cell(row, idx, "quota")),
			Tokens:  toInt64(cell(row, idx, "tokens")),
			Errors:  toInt64(cell(row, idx, "errors")),
		}
		// dim_id 可能是数字(channel/user/token)或字符串(model)
		if s := toStr(cell(row, idx, "dim_id")); s != "" {
			rr.DimID = s
		} else {
			rr.DimID = strconv.FormatInt(toInt64(cell(row, idx, "dim_id")), 10)
		}
		rr.QuotaUSD = float64(rr.Quota) / quotaPerUnit
		rows = append(rows, rr)
	}
	if dim == "channel" {
		fillChannelNames(ctx, up, rows)
	}
	return rows, dim, nil
}

// fillChannelNames 用 channels_list_all 把 channel 维度 dim_name 补齐（logs.channel_name 为空）。
func fillChannelNames(ctx context.Context, up upstream.Upstream, rows []RankRow) {
	res, err := up.SQLExec(ctx, "channels_list_all", map[string]any{"limit": 2000})
	if err != nil {
		return
	}
	idx := colIndex(res.Columns)
	names := map[string]string{}
	for _, row := range res.Rows {
		id := strconv.FormatInt(toInt64(cell(row, idx, "id")), 10)
		names[id] = toStr(cell(row, idx, "name"))
	}
	for i := range rows {
		if name, ok := names[rows[i].DimID]; ok && name != "" {
			rows[i].DimName = name
		}
	}
}

// SeriesPoint 是时间趋势数据点（ts=当天0点秒级 unix）。
type SeriesPoint struct {
	TS       int64   `json:"ts"`
	Calls    int64   `json:"calls"`
	Quota    int64   `json:"quota"`
	QuotaUSD float64 `json:"quota_usd"`
	Errors   int64   `json:"errors"`
}

// Series 取按天聚合的时间趋势。
func Series(ctx context.Context, up upstream.Upstream, r timeRange, userID int64) ([]SeriesPoint, error) {
	res, err := up.SQLExec(ctx, "dashboard.trend_daily", map[string]any{
		"from_sec": r.From, "to_sec": r.To, "user_id": userID,
	})
	if err != nil {
		return nil, err
	}
	idx := colIndex(res.Columns)
	pts := make([]SeriesPoint, 0, len(res.Rows))
	for _, row := range res.Rows {
		q := toInt64(cell(row, idx, "quota"))
		pts = append(pts, SeriesPoint{
			TS:       toInt64(cell(row, idx, "day_bucket")) * 86400,
			Calls:    toInt64(cell(row, idx, "calls")),
			Quota:    q,
			QuotaUSD: float64(q) / quotaPerUnit,
			Errors:   toInt64(cell(row, idx, "errors")),
		})
	}
	return pts, nil
}

// UserOption 是过滤栏用户下拉的一项。
type UserOption struct {
	UserID   int64   `json:"user_id"`
	Username string  `json:"username"`
	QuotaUSD float64 `json:"quota_usd"`
}

// Users 取窗口内有消费的用户（按消耗降序），供过滤栏下拉。
func Users(ctx context.Context, up upstream.Upstream, r timeRange, n int) ([]UserOption, error) {
	res, err := up.SQLExec(ctx, "dashboard.user_list", map[string]any{
		"from_sec": r.From, "to_sec": r.To, "n": n,
	})
	if err != nil {
		return nil, err
	}
	idx := colIndex(res.Columns)
	out := make([]UserOption, 0, len(res.Rows))
	for _, row := range res.Rows {
		q := toInt64(cell(row, idx, "quota"))
		out = append(out, UserOption{
			UserID:   toInt64(cell(row, idx, "user_id")),
			Username: toStr(cell(row, idx, "username")),
			QuotaUSD: float64(q) / quotaPerUnit,
		})
	}
	return out, nil
}

// colIndex 把列名 → 列下标，便于按名取值（容忍列顺序变化）。
// 不存在的列在 cell() 中按缺失处理。
func colIndex(cols []string) map[string]int {
	m := make(map[string]int, len(cols))
	for i, c := range cols {
		m[c] = i
	}
	return m
}

// at 安全取行内第 i 列（i<0 或越界返回 nil）。
func at(row []any, i int) any {
	if i < 0 || i >= len(row) {
		return nil
	}
	return row[i]
}

// cell 按列名取行内单元格；列名不存在或越界返回 nil（避免 map 零值误取第 0 列）。
func cell(row []any, idx map[string]int, name string) any {
	i, ok := idx[name]
	if !ok {
		return nil
	}
	return at(row, i)
}
