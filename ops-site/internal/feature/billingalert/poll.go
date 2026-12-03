package billingalert

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

type featureRuntime struct {
	store
	deps    shell.Deps
	baseURL string
}

func (f featureRuntime) api(stationID string) (upstream.BillingAlertAPI, error) {
	if f.deps.Stations == nil || f.deps.Upstream == nil {
		return nil, errors.New("未配置运营站点")
	}
	st, ok := f.deps.Stations.Get(stationID)
	if !ok || st.IsMain {
		return nil, errors.New("仅支持已登记的非主站")
	}
	client, ok := f.deps.Upstream(stationID).(upstream.BillingAlertAPI)
	if !ok {
		return nil, errors.New("计费接口不可用")
	}
	return client, nil
}

func toAlert(row upstream.BillingAlertRow) alert {
	var other struct {
		Cache           int64 `json:"cache_tokens"`
		CacheCreation   int64 `json:"cache_creation_tokens"`
		CacheCreation5m int64 `json:"cache_creation_tokens_5m"`
		CacheCreation1h int64 `json:"cache_creation_tokens_1h"`
		Admin           struct {
			Unit     float64 `json:"reconciliation_quota_per_unit"`
			Backfill struct {
				Reason   string `json:"reason"`
				Abnormal bool   `json:"upstream_stream_abnormal"`
				End      string `json:"upstream_stream_end_reason"`
			} `json:"usage_backfill"`
		} `json:"admin_info"`
	}
	if json.Unmarshal([]byte(row.Other), &other) != nil { // 诊断字段损坏不应导致异常记录丢失。
		return alert{RequestID: row.RequestID, UpstreamID: row.UpstreamID, CreatedAt: row.CreatedAt, Model: row.Model, Quota: row.Quota, Input: row.Input, Output: row.Output, Status: row.Status}
	}
	cacheCreation := other.CacheCreation
	if other.CacheCreation5m > 0 || other.CacheCreation1h > 0 {
		cacheCreation = other.CacheCreation5m + other.CacheCreation1h
	}
	return alert{RequestID: row.RequestID, UpstreamID: row.UpstreamID, CreatedAt: row.CreatedAt, Model: row.Model, Quota: row.Quota, Unit: other.Admin.Unit, Input: row.Input, Output: row.Output, Cache: other.Cache, CacheCreation: cacheCreation, Status: row.Status, Reason: other.Admin.Backfill.Reason, UpstreamAbnormal: other.Admin.Backfill.Abnormal, EndReason: other.Admin.Backfill.End}
}

func (f featureRuntime) run(ctx context.Context) error {
	for _, st := range f.deps.Stations.BusinessStations() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := f.poll(ctx, st.ID, time.Now().Unix()-10); err != nil && f.deps.Logger != nil {
			f.deps.Logger.Warn("扣费异常拉取失败", "station", st.ID, "err", err)
		}
		if err := f.push(ctx, st.ID, st.Name); err != nil && f.deps.Logger != nil {
			f.deps.Logger.Warn("扣费异常通知失败", "station", st.ID, "err", err)
		}
	}
	return nil
}

func (f featureRuntime) poll(ctx context.Context, station string, end int64) error {
	api, err := f.api(station)
	if err != nil {
		return err
	}
	cursor, err := f.cursor(ctx, station)
	if err != nil {
		return err
	}
	if cursor.after == 0 {
		if cursor.until >= end {
			return nil
		}
		// 窗口重叠可补到跨轮边界和短暂延迟落库的记录。
		cursor.start, cursor.end = max(0, end-120), end
		if cursor.until > 0 {
			cursor.start = max(0, cursor.until-60)
			cursor.end = min(end, cursor.start+300)
		}
	}
	for range 50 {
		page, err := api.BillingAlerts(ctx, cursor.start, cursor.end, cursor.after)
		if err != nil {
			return err
		}
		for _, row := range page.Items {
			switch row.Status {
			case "failed", "skipped", "warning":
				if row.RequestID == "" {
					continue
				}
				if err := f.ingest(ctx, station, toAlert(row)); err != nil {
					return err
				}
			}
		}
		if !page.HasMore {
			return f.saveCursor(ctx, station, pollCursor{until: cursor.end})
		}
		if page.Next <= cursor.after {
			return errors.New("异常接口分页游标未推进")
		}
		// 先持久化本页异常，再保存断点。中途失败时可安全重读该页。
		cursor.after = page.Next
		if err := f.saveCursor(ctx, station, cursor); err != nil {
			return err
		}
	}
	return nil
}

func (f featureRuntime) push(ctx context.Context, station, name string) error {
	notifier := f.deps.BillingAlertNotify
	if notifier == nil {
		return nil
	}
	if _, noop := notifier.(notify.Noop); noop {
		return nil
	}
	if st, ok := f.deps.Stations.Get(station); !ok || st.IsMain {
		return nil
	}
	cfg, err := f.loadNotificationConfig(ctx)
	if err != nil {
		return err
	}
	// 正数门槛按原扣费快照的换算率比较，缺少换算率的历史记录不参与金额判断。
	rows, err := f.db.QueryContext(ctx, `SELECT id,snapshot,state FROM billing_alert
		WHERE station=? AND notified=0 AND state='pending' AND `+nonzeroCharge+`
		AND (CAST(? AS REAL)=0 OR (
			json_extract(snapshot, '$.quota_per_unit') > 0 AND
			json_extract(snapshot, '$.quota') * 1.0 / json_extract(snapshot, '$.quota_per_unit') > CAST(? AS REAL)))
		ORDER BY id LIMIT 10`, station, cfg.MinAmountUSD, cfg.MinAmountUSD)
	if err != nil {
		return err
	}
	items, err := scanAlerts(rows)
	if err != nil || len(items) == 0 {
		return err
	}
	var body strings.Builder
	fmt.Fprintf(&body, "### 扣费异常预警\n\n业务站：%s · %d 条待核对\n\n", noticeText(name), len(items))
	for _, a := range items {
		reason := a.Reason
		if a.UpstreamAbnormal {
			reason = "上游流异常 " + a.EndReason
		}
		fmt.Fprintf(&body, "- 请求 %s｜%s｜%s\n", noticeText(a.RequestID), noticeText(a.Model), noticeText(reason))
	}
	if f.baseURL != "" {
		fmt.Fprintf(&body, "\n[打开待处理列表](%s/f/billingalert/?station=%s)", f.baseURL, url.QueryEscape(station))
	}
	if err := notifier.Send(ctx, body.String()); err != nil {
		return err
	}
	tx, err := f.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, a := range items {
		if _, err := tx.ExecContext(ctx, `UPDATE billing_alert SET notified=1 WHERE id=?`, a.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func noticeText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.NewReplacer("&", "＆", "<", "＜", ">", "＞", "[", "［", "]", "］", "(", "（", ")", "）", "`", "＇", "@", "＠", "*", "＊").Replace(s)
}
