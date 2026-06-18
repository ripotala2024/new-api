package dashboard

import (
	"context"
	"sort"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// topErrorsLimit 是快照中保留的渠道错误明细条数（按错误数降序 Top-N）。
const topErrorsLimit = 20

// channelCountsTemplate 按渠道聚合 calls+errors 的主站模板。
// 复用已存在的 dashboard.rank_by_channel（出参 dim_id/dim_name/calls/quota/tokens/errors），
// 仅取 dim_id→channel_id、calls、errors 三列，避免新增模板。
const channelCountsTemplate = "dashboard.rank_by_channel"

// AggregateChannelCounts 拉 [fromSec,toSec) 窗口内按渠道的 calls+errors 计数。
// 成功调用只取聚合计数（不拉明细），用于渠道质量中心采集。
func AggregateChannelCounts(ctx context.Context, up upstream.Upstream, fromSec, toSec int64) ([]ChannelCount, error) {
	res, err := up.SQLExec(ctx, channelCountsTemplate, map[string]any{
		"from_sec": fromSec, "to_sec": toSec, "n": 100,
	})
	if err != nil {
		return nil, err
	}
	idx := colIndex(res.Columns)
	out := make([]ChannelCount, 0, len(res.Rows))
	for _, row := range res.Rows {
		out = append(out, ChannelCount{
			ChannelID: toInt64(cell(row, idx, "dim_id")),
			Calls:     toInt64(cell(row, idx, "calls")),
			Errors:    toInt64(cell(row, idx, "errors")),
		})
	}
	return out, nil
}

// Aggregate 从上游拉渠道列表 + 窗口错误数，聚合为一份健康快照（纯逻辑，便于测试）。
// windowSec 为错误统计时间窗；ts 为快照时间戳（秒级）。
func Aggregate(ctx context.Context, up upstream.Upstream, windowSec int, ts int64) (HealthSnapshot, error) {
	snap := HealthSnapshot{TS: ts, WindowSec: windowSec}

	// 1) 渠道列表 → 状态计数 + id→name 映射
	listRes, err := up.SQLExec(ctx, "channels_list_all", map[string]any{"limit": 2000})
	if err != nil {
		return snap, err
	}
	names := map[int]string{}
	for _, row := range listRes.Rows {
		if len(row) < 4 {
			continue
		}
		id := toInt(row[0])
		names[id] = toStr(row[1])
		snap.Total++
		switch toInt(row[3]) {
		case statusEnabled:
			snap.Enabled++
		case statusManualDisabled:
			snap.ManuallyDisabled++
		case statusAutoDisabled:
			snap.AutoDisabled++
		}
	}

	// 2) 窗口错误数（按渠道）
	fromSec := ts - int64(windowSec)
	errRes, err := up.SQLExec(ctx, "report.error_count_by_channel", map[string]any{
		"from_sec": fromSec, "limit": 2000,
	})
	if err != nil {
		return snap, err
	}
	var details []ChannelError
	for _, row := range errRes.Rows {
		if len(row) < 2 {
			continue
		}
		cid := toInt(row[0])
		cnt := toInt64(row[1])
		snap.TotalErrors += cnt
		details = append(details, ChannelError{ChannelID: cid, Name: names[cid], Errors: cnt})
	}

	// 3) 按错误数降序取 Top-N 作为明细
	sort.Slice(details, func(i, j int) bool { return details[i].Errors > details[j].Errors })
	if len(details) > topErrorsLimit {
		details = details[:topErrorsLimit]
	}
	snap.TopErrors = details
	return snap, nil
}
