package datasource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
)

const (
	quotaPerUnit         = 500000.0 // new-api 内部单位：500000 = 1 USD
	maxRawQuota          = 5e14     // 1e9 USD × 500000，防异常数据
	maxResponseBodySize  = 1 << 20  // 1MB，防内存耗尽
	balanceQueryEndpoint = "/api/user/self"
	defaultRetentionDays = 7

	// stateOK 余额非告警态。
	stateOK = "ok"
	// stateBelow 余额跌破阈值告警态。
	stateBelow = "below"
)

// StateOf 二态判定。对照 _legacy >= 语义：balance >= threshold（且 threshold>0）为非告警。
// threshold<=0 视为未配置阈值，恒为 ok。迁自 balance.StateOf，逻辑不变。
func StateOf(balance, threshold float64) string {
	if threshold <= 0 {
		return stateOK
	}
	if balance < threshold {
		return stateBelow
	}
	return stateOK
}

// ShouldAlert 对照 _legacy checkAndAlert 状态跳变：仅"上次非 below 且本次 below"告警。
// prev 为空（无上次记录）时不告警（对照 legacy: 取不到上次记录则 return）。迁自 balance.ShouldAlert，逻辑不变。
func ShouldAlert(prevState, curState string) bool {
	if prevState == "" {
		return false
	}
	return prevState != stateBelow && curState == stateBelow
}

// QueryBalance 直连被监控站查余额（USD）。迁自 balance.QueryBalance，逻辑不变。
// Authorization: {sk}（无 Bearer 前缀）；New-Api-User: {userID}；余额 = quota/500000。
func QueryBalance(ctx context.Context, baseURL, sk string, userID int64) (float64, error) {
	url := strings.TrimRight(baseURL, "/") + balanceQueryEndpoint
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", sk)
	req.Header.Set("New-Api-User", strconv.FormatInt(userID, 10))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("upstream status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodySize))
	if err != nil {
		return 0, fmt.Errorf("read body: %w", err)
	}
	var userResp struct {
		Success bool `json:"success"`
		Data    struct {
			Quota int64 `json:"quota"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &userResp); err != nil {
		return 0, fmt.Errorf("parse response: %w", err)
	}
	if !userResp.Success {
		return 0, fmt.Errorf("upstream returned success=false")
	}
	rawQuota := userResp.Data.Quota
	if rawQuota < 0 {
		return 0, fmt.Errorf("invalid response: negative quota (%d)", rawQuota)
	}
	if float64(rawQuota) > maxRawQuota {
		return 0, fmt.Errorf("invalid response: quota (%d) exceeds max", rawQuota)
	}
	return float64(rawQuota) / quotaPerUnit, nil
}

// PollJob 5min 采集：遍历 enabled target → 查余额 → 写 history → 状态边沿触发告警。
// 迁自 balance.PollJob，store 调用改用 datasourcestore.Store 的 Upstream* 方法。
type PollJob struct {
	store    *datasourcestore.Store
	notify   notify.DingTalk
	queryFn  queryFunc
	rpaFn    rpaQueryFunc // RPA 站点余额抓取（连 CDP）；nil 时 RPA 站点报错跳过
	rpaCDPURL string      // CDP 端点（HTTP 基址）
	now      nowFunc
	logger   *slog.Logger
}

// rpaQueryFunc 抓取 RPA 站点快照：endpoint=CDP 基址，balanceURL=余额页，adapter=适配器名，
// loginURLPattern=自定义登录页正则模式（空则走通用规则）。
// 返回余额与可选的页面直抓消耗（today/month/total）。
type rpaQueryFunc func(ctx context.Context, endpoint, balanceURL, adapter, loginURLPattern string) (RPASnapshot, error)

// nowFunc 取当前秒级时间（注入便于测试）。
type nowFunc func() int64

// runOnce 跑一轮采集。故障隔离：单 target 失败写 ok=0 history 并继续，不影响其余。
func (j *PollJob) runOnce(ctx context.Context) error {
	targets, err := j.store.ListEnabledUpstream(ctx)
	if err != nil {
		return err
	}
	for _, t := range targets {
		j.pollTarget(ctx, t)
	}
	return nil
}

// PollByID 即时采集单个 target（供新增/导入后触发，避免干等一个轮询周期）。
// 未启用或不存在则静默跳过。满足 upstreamHandler 的 upstreamPoller 接口。
func (j *PollJob) PollByID(ctx context.Context, id int64) {
	t, err := j.store.GetUpstream(ctx, id)
	if err != nil {
		if j.logger != nil {
			j.logger.Warn("upstream poll-by-id: target not found", "id", id, "err", err)
		}
		return
	}
	if !t.Enabled {
		return
	}
	j.pollTarget(ctx, t)
}

// pollTarget 采集单个 target：查余额 → 写 history → 状态边沿触发告警。
func (j *PollJob) pollTarget(ctx context.Context, t datasourcestore.UpstreamTarget) {
	now := j.nowSec()
	// 取上一条成功点的状态作为 prev（边沿检测，对照 legacy Offset(1)）。
	var prevState string
	if last, ok, e := j.store.UpstreamLastSuccess(ctx, t.ID); e == nil && ok {
		prevState = StateOf(last.Balance, t.Threshold)
	}

	snap, qErr := j.queryBalance(ctx, t)
	if qErr != nil {
		_ = j.store.InsertUpstreamHistory(ctx, datasourcestore.UpstreamHistory{
			TargetID: t.ID, Balance: 0, OK: false, ErrMsg: qErr.Error(), CheckedAt: now,
		})
		// 验证码告警：检测到验证码时发钉钉通知运营人员手动登录。
		var captchaErr RPACaptchaError
		if errors.As(qErr, &captchaErr) && j.notify != nil {
			if err := j.notify.Send(ctx, alert.CaptchaMarkdown(t.Name, captchaErr.SiteURL, 1)); err != nil && j.logger != nil {
				j.logger.Warn("captcha alert send failed", "target", t.Name, "err", err)
			}
		}
		// 登录态失效保护：检测到 auth-expired 时发告警并建议暂停站点采集。
		var authErr RPAAuthExpiredError
		if errors.As(qErr, &authErr) && j.notify != nil {
			if err := j.notify.Send(ctx, alert.AuthExpiredMarkdown(t.Name, authErr.SiteURL, 1)); err != nil && j.logger != nil {
				j.logger.Warn("auth-expired alert send failed", "target", t.Name, "err", err)
			}
		}
		// 通用采集失败告警：上次成功 → 本次失败的状态跳变（非 captcha/auth 专项告警已覆盖的情况）。
		if prevState != "" && j.notify != nil && !errors.As(qErr, &captchaErr) && !errors.As(qErr, &authErr) {
			if err := j.notify.Send(ctx, alert.QueryFailedMarkdown(t.Name, qErr.Error(), 1)); err != nil && j.logger != nil {
				j.logger.Warn("query-failed alert send failed", "target", t.Name, "err", err)
			}
		}
		if j.logger != nil {
			j.logger.Warn("upstream query failed", "target", t.Name, "err", qErr)
		}
		return
	}
	bal := snap.Balance
	if err := j.store.InsertUpstreamHistory(ctx, datasourcestore.UpstreamHistory{
		TargetID: t.ID, Balance: bal, OK: true, CheckedAt: now,
		ScrapedToday: snap.Today, ScrapedWeek: snap.Week, ScrapedMonth: snap.Month, ScrapedTotal: snap.Total,
	}); err != nil {
		if j.logger != nil {
			j.logger.Warn("upstream insert history failed", "target", t.Name, "err", err)
		}
		return
	}

	cur := StateOf(bal, t.Threshold)
	if ShouldAlert(prevState, cur) && j.notify != nil {
		if err := j.notify.Send(ctx, alert.BalanceMarkdown(t.Name, bal, t.Threshold, 1)); err != nil && j.logger != nil {
			j.logger.Warn("upstream alert send failed", "target", t.Name, "err", err)
		}
	}
}

// queryBalance 按站点类型分发余额抓取：rpa 走 CDP（BaseURL=余额页，SK=适配器名），
// 其余走 HTTP API（queryFn）。RPA 抓取函数未注入时显式报错，便于定位配置缺失。
// RPA 站点检测登录态：URL 模式匹配或 auth-expired 错误码触发保护，暂停采集并告警。
func (j *PollJob) queryBalance(ctx context.Context, t datasourcestore.UpstreamTarget) (RPASnapshot, error) {
	if t.SiteType == "rpa" {
		if j.rpaFn == nil {
			return RPASnapshot{}, fmt.Errorf("rpa 抓取未启用（rpaFn 未注入）")
		}
		snap, err := j.rpaFn(ctx, j.rpaCDPURL, t.BaseURL, t.SK, t.LoginURLPattern)
		if err != nil {
			// 登录态失效检测：auth-expired 错误码 → 返回 RPAAuthExpiredError 触发保护
			if strings.Contains(err.Error(), "auth-expired") {
				return RPASnapshot{}, RPAAuthExpiredError{SiteURL: t.BaseURL, Err: err}
			}
			return RPASnapshot{}, err
		}
		// URL 模式匹配：当前页面 URL 匹配登录页 pattern → 返回 RPAAuthExpiredError
		if t.LoginURLPattern != "" && snap.CurrentURL != "" {
			if matchesLoginURL(snap.CurrentURL, t.LoginURLPattern) {
				return RPASnapshot{}, RPAAuthExpiredError{
					SiteURL: t.BaseURL,
					Err:     fmt.Errorf("检测到登录页面：%s", snap.CurrentURL),
				}
			}
		}
		return snap, nil
	}
	bal, err := j.queryFn(ctx, t.BaseURL, t.SK, t.UserID)
	if err != nil {
		return RPASnapshot{}, err
	}
	return RPASnapshot{Balance: bal}, nil
}

// matchesLoginURL 判断当前 URL 是否匹配登录页模式（简单子串匹配，可扩展为正则）。
func matchesLoginURL(currentURL, pattern string) bool {
	return strings.Contains(currentURL, pattern)
}

func (j *PollJob) nowSec() int64 {
	if j.now != nil {
		return j.now()
	}
	return nowSecUpstream()
}

// DailyJob 日聚合：每小时把当日成功 history 聚合进 ds_upstream_daily（幂等 upsert），并清理过期 history。
// 决策 D-BAL-1：jobs 砍 cron，"每日聚合"用"每小时幂等 upsert 当日聚合"实现，等价且不丢实时性。迁自 balance.DailyJob。
type DailyJob struct {
	store         *datasourcestore.Store
	now           nowFunc
	logger        *slog.Logger
	retentionDays int64
}

// runOnce 跑一轮日聚合 + 清理。
func (j *DailyJob) runOnce(ctx context.Context) error {
	now := j.nowSec()
	today := dayStringUpstream(now)
	// 当日 00:00 本地时区秒（反推：取今天起点）。
	dayStart := dayStartSecUpstream(now)

	targets, err := j.store.ListAllUpstream(ctx)
	if err != nil {
		return err
	}
	for _, t := range targets {
		j.aggregateTarget(ctx, t, today, dayStart)
	}

	retention := j.retentionDays
	if retention <= 0 {
		retention = defaultRetentionDays
	}
	if _, err := j.store.PurgeUpstreamHistoryBefore(ctx, now-retention*86400); err != nil && j.logger != nil {
		j.logger.Warn("purge upstream history failed", "err", err)
	}
	return nil
}

// aggregateTarget 聚合单个 target 当日 history 并 upsert 到 ds_upstream_daily。
func (j *DailyJob) aggregateTarget(ctx context.Context, t datasourcestore.UpstreamTarget, today string, dayStart int64) {
	pts, err := j.store.UpstreamHistorySince(ctx, t.ID, dayStart)
	if err != nil {
		if j.logger != nil {
			j.logger.Warn("daily history fetch failed", "target", t.Name, "err", err)
		}
		return
	}
	if len(pts) == 0 {
		return
	}
	balances := make([]float64, len(pts))
	for i, p := range pts {
		balances[i] = p.Balance
	}
	r := ComputeConsume(balances)
	if err := j.store.UpsertUpstreamDaily(ctx, t.ID, today, r.OpenBalance, r.CloseBalance, r.Consumed, r.Recharged, r.MinBalance); err != nil && j.logger != nil {
		j.logger.Warn("daily upsert failed", "target", t.Name, "err", err)
	}
}

func (j *DailyJob) nowSec() int64 {
	if j.now != nil {
		return j.now()
	}
	return nowSecUpstream()
}

// dayStartSecUpstream 返回 sec 所在本地自然日 00:00 的秒级 unix。迁自 balance.dayStartSec。
func dayStartSecUpstream(sec int64) int64 {
	t := time.Unix(sec, 0)
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location()).Unix()
}

// ConsumeResult 是对一段升序余额序列的消耗/充值分解结果。迁自 balance.ConsumeResult。
type ConsumeResult struct {
	Consumed     float64
	Recharged    float64
	OpenBalance  float64
	CloseBalance float64
	MinBalance   float64
}

// ComputeConsume 对升序时间的余额序列分段累加：下降计消耗，正向跳变计充值。
// 充值不计入消耗；持平跳过；单点/空序列 consumed=recharged=0。迁自 balance.ComputeConsume，逻辑不变。
func ComputeConsume(balances []float64) ConsumeResult {
	var r ConsumeResult
	if len(balances) == 0 {
		return r
	}
	r.OpenBalance = balances[0]
	r.CloseBalance = balances[len(balances)-1]
	r.MinBalance = balances[0]
	for i, b := range balances {
		if b < r.MinBalance {
			r.MinBalance = b
		}
		if i == 0 {
			continue
		}
		d := b - balances[i-1]
		switch {
		case d < 0:
			r.Consumed += -d
		case d > 0:
			r.Recharged += d
		}
	}
	return r
}
