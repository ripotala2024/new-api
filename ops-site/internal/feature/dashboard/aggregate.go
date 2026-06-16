package dashboard

import (
	"context"
	"sort"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// topErrorsLimit 是快照中保留的渠道错误明细条数（按错误数降序 Top-N）。
const topErrorsLimit = 20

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
