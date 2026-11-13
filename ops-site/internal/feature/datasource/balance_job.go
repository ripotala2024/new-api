package datasource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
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

// balanceHTTPClient 是被监控站点余额查询专用客户端：IPv4 优先、IPv6 兜底。
//
// 起因：部分被监控站点（如 onebool.com）挂在 Cloudflare 上，其 IPv6 边缘会在 TLS
// 握手阶段回 RST，而 TCP 握手本身是成功的。Go 的 Happy Eyeballs 双栈回退只覆盖
// TCP dial 层——TCP 一连上就算 dial 成功，之后 TLS 阶段的 RST 已超出回退范围，
// 不会再退回 IPv4。于是每轮采集按系统选到 A 还是 AAAA 五五开地失败，表现为
// 「余额时有时无」而非彻底不可用。
//
// 故这里显式先试 tcp4，仅当 IPv4 不可用（无 A 记录或连不通）才回落 tcp6，
// 既修掉 Cloudflare IPv6 的 RST，也不牺牲纯 IPv6 站点的可达性。
var balanceHTTPClient = &http.Client{
	Timeout:   30 * time.Second,
	Transport: newIPv4FirstTransport(),
}

// newIPv4FirstTransport 克隆默认 Transport 并替换 DialContext 为 IPv4 优先策略。
func newIPv4FirstTransport() *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = func(ctx context.Context, _, addr string) (net.Conn, error) {
		d := &net.Dialer{Timeout: 10 * time.Second}
		conn, err4 := d.DialContext(ctx, "tcp4", addr)
		if err4 == nil {
			return conn, nil
		}
		conn, err6 := d.DialContext(ctx, "tcp6", addr)
		if err6 == nil {
			return conn, nil
		}
		return nil, fmt.Errorf("dial %s failed (ipv4: %v; ipv6: %v)", addr, err4, err6)
	}
	return tr
}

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
	resp, err := balanceHTTPClient.Do(req)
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
	// 负 quota = 欠费，属合法业务态，照常换算入库；仅对称限幅拦截异常数据。
	if math.Abs(float64(rawQuota)) > maxRawQuota {
		return 0, fmt.Errorf("invalid response: quota (%d) exceeds max", rawQuota)
	}
	return float64(rawQuota) / quotaPerUnit, nil
}

var (
	kimiBalanceEndpoint = "https://api.moonshot.cn/v1/users/me/balance"
)

const (
	maxKimiBalance = 10000000.0 // 1000万元人民币上限，防异常数据

	// sub2apiUsagePath 是 sub2api 网关级用量端点（用站点 API Key 鉴权，非面板 JWT）。
	sub2apiUsagePath = "/v1/usage"
	// maxSub2APIBalance 为 10 亿美元上限，防异常数据（与 maxRawQuota 的 USD 口径一致）。
	maxSub2APIBalance = 1e9

	// teamoBalancePath 是 TeamoRouter 官方开放接口的余额端点（用站点 API Key 鉴权）。
	teamoBalancePath = "/v1/billing/balance"
)

// QueryBalanceKimi 查询 Kimi 官方 API 余额（返回人民币原值）。
// API: GET https://api.moonshot.cn/v1/users/me/balance
// Auth: Authorization: Bearer {sk}
// Response: {"code":0,"data":{"available_balance":49.58},"status":true}
// baseURL 参数保留（兼容接口契约），实际忽略（Kimi 固定用官方域名）。
// 返回值单位：人民币（RMB），不转换为美元。
func QueryBalanceKimi(ctx context.Context, baseURL, sk string, userID int64) (float64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, kimiBalanceEndpoint, nil)
	if err != nil {
		return 0, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+sk)

	resp, err := balanceHTTPClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return 0, fmt.Errorf("auth failed: status %d", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("upstream status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodySize))
	if err != nil {
		return 0, fmt.Errorf("read body: %w", err)
	}

	var kimiResp struct {
		Code   int  `json:"code"`
		Status bool `json:"status"`
		Data   struct {
			AvailableBalance float64 `json:"available_balance"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &kimiResp); err != nil {
		return 0, fmt.Errorf("parse response: %w", err)
	}

	if kimiResp.Code != 0 || !kimiResp.Status {
		return 0, fmt.Errorf("upstream returned code=%d status=%v", kimiResp.Code, kimiResp.Status)
	}

	balance := kimiResp.Data.AvailableBalance
	// 防异常数据：按 1000万元人民币上限
	if math.Abs(balance) > maxKimiBalance {
		return 0, fmt.Errorf("invalid balance: %.2f RMB exceeds max", balance)
	}

	return balance, nil
}

// QueryBalanceSub2API 查询 sub2api 站点余额（USD 原值，不换算）。
// API: GET {baseURL}/v1/usage
// Auth: Authorization: Bearer {sk}（站点网关 API Key，形如 sk-xxx；面板 JWT 走 /api/v1/* 另一套，此处不用）
// Response: {"balance":411.18,"remaining":411.18,"unit":"USD","mode":"unrestricted","usage":{...}}
//
// 仅取 balance/remaining（账户级钱包余额）。响应里的 usage.* 是「本 API Key」维度
// （上游按 apiKey.ID 过滤），与账户级历史口径差几个数量级，故一律不取——调用方只填
// RPASnapshot.Balance，消耗字段留 nil 交由展示层按余额差值推算。
//
// balance 缺失时回退 remaining：unrestricted 钱包模式两者同值，而订阅模式只有 remaining。
// userID 参数保留以对齐 queryFn 接口契约，sub2api 鉴权只认 Bearer，实际忽略。
func QueryBalanceSub2API(ctx context.Context, baseURL, sk string, userID int64) (float64, error) {
	url := strings.TrimRight(baseURL, "/") + sub2apiUsagePath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+sk)

	resp, err := balanceHTTPClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return 0, fmt.Errorf("auth failed: status %d", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("upstream status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodySize))
	if err != nil {
		return 0, fmt.Errorf("read body: %w", err)
	}

	// 指针区分「字段缺失」与「显式为 0」：余额恰为 0 是合法业务态，不能当缺失回退。
	var usageResp struct {
		Balance   *float64 `json:"balance"`
		Remaining *float64 `json:"remaining"`
		IsValid   *bool    `json:"isValid"`
	}
	if err := json.Unmarshal(body, &usageResp); err != nil {
		return 0, fmt.Errorf("parse response: %w", err)
	}

	// isValid=false 表示 Key 失效/被禁用，此时余额不可信。
	if usageResp.IsValid != nil && !*usageResp.IsValid {
		return 0, fmt.Errorf("upstream reports key invalid")
	}

	balance := usageResp.Balance
	if balance == nil {
		balance = usageResp.Remaining
	}
	if balance == nil {
		return 0, fmt.Errorf("no balance in response")
	}

	// 负余额 = 欠费，属合法业务态，照常入库；仅对称限幅拦截异常数据。
	if math.Abs(*balance) > maxSub2APIBalance {
		return 0, fmt.Errorf("invalid balance: %.2f USD exceeds max", *balance)
	}

	return *balance, nil
}

// QueryBalanceTeamo 查询 TeamoRouter 站点余额（返回接口给出的原值，不做币种换算）。
// API: GET {baseURL}/v1/billing/balance
// Auth: Authorization: Bearer {sk}（站点 API Key，形如 sk-teamo-xxx）
// Response: {"balance":{"value":"85.320000","currency":"USD"}}
//
// 与 sub2api 的两点差异，是这里不能复用 QueryBalanceSub2API 的原因：
//  1. 余额是嵌套对象（balance.value）而非顶层标量；
//  2. value 是字符串而非数字，须显式 ParseFloat——用 float64 直解会 unmarshal 失败。
//
// 该站另有 /v1/billing/costs（区间账单）与 /v1/usage（区间 token 用量），但两者都是
// 「当前鉴权 API Key」维度而非账户级，与 sub2api 同样的口径问题，故一律不取：调用方
// 只填 RPASnapshot.Balance，消耗字段留 nil 交由展示层按余额差值推算。
//
// userID 参数保留以对齐 queryFn 接口契约，TeamoRouter 鉴权只认 Bearer，实际忽略。
func QueryBalanceTeamo(ctx context.Context, baseURL, sk string, userID int64) (float64, error) {
	url := strings.TrimRight(baseURL, "/") + teamoBalancePath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+sk)

	resp, err := balanceHTTPClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()

	// 文档定义 401 有 missing_auth_credential / invalid_api_key 两种，均属 Key 不可用。
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return 0, fmt.Errorf("auth failed: status %d", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("upstream status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodySize))
	if err != nil {
		return 0, fmt.Errorf("read body: %w", err)
	}

	// 指针区分「字段缺失」与「显式空串」：余额恰为 "0" 是合法业务态，不能当缺失。
	var balResp struct {
		Balance *struct {
			Value    *string `json:"value"`
			Currency string  `json:"currency"`
		} `json:"balance"`
	}
	if err := json.Unmarshal(body, &balResp); err != nil {
		return 0, fmt.Errorf("parse response: %w", err)
	}
	if balResp.Balance == nil || balResp.Balance.Value == nil {
		return 0, fmt.Errorf("no balance in response")
	}

	balance, err := strconv.ParseFloat(strings.TrimSpace(*balResp.Balance.Value), 64)
	if err != nil {
		return 0, fmt.Errorf("parse balance value %q: %w", *balResp.Balance.Value, err)
	}

	// 负余额 = 欠费，属合法业务态，照常入库；仅对称限幅拦截异常数据。
	if math.Abs(balance) > maxSub2APIBalance {
		return 0, fmt.Errorf("invalid balance: %.2f exceeds max", balance)
	}

	return balance, nil
}

// PollJob 5min 采集：遍历 enabled target → 查余额 → 写 history → 状态边沿触发告警。
// 迁自 balance.PollJob，store 调用改用 datasourcestore.Store 的 Upstream* 方法。
type PollJob struct {
	store     *datasourcestore.Store
	notify    notify.DingTalk
	gate      *alertGate // 告警收敛门控；nil 时放行（旧构造路径/部分测试）
	queryFn   queryFunc
	rpaFn     rpaQueryFunc // RPA 站点余额抓取（连 CDP）；nil 时 RPA 站点报错跳过
	rpaCDPURL string       // CDP 端点（HTTP 基址）
	now       nowFunc
	logger    *slog.Logger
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

// pollTarget 采集单个 target：查余额 → 写 history → 告警经 gate 收敛后发送。
func (j *PollJob) pollTarget(ctx context.Context, t datasourcestore.UpstreamTarget) {
	now := j.nowSec()
	// 有过成功记录才发通用失败告警（对照 legacy：从未成功的新站不报失败）。
	_, hadSuccess, _ := j.store.UpstreamLastSuccess(ctx, t.ID)

	snap, qErr := j.queryBalanceWithRetry(ctx, t, 3)
	if qErr != nil {
		_ = j.store.InsertUpstreamHistory(ctx, datasourcestore.UpstreamHistory{
			TargetID: t.ID, Balance: 0, OK: false, ErrMsg: qErr.Error(), CheckedAt: now,
		})
		j.alertFailure(ctx, t, qErr, hadSuccess)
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
	// 采集成功 = 三类失败告警条件消失，收敛计数重置。
	if j.gate != nil {
		j.gate.Resolve(ctx, t.ID, alertTypeQueryFailed)
		j.gate.Resolve(ctx, t.ID, alertTypeCaptcha)
		j.gate.Resolve(ctx, t.ID, alertTypeAuthExpired)
	}
	j.alertBalance(ctx, t, bal)
}

// alertFailure 失败分支告警：按错误类型分流到对应告警类型，经 gate 收敛。
func (j *PollJob) alertFailure(ctx context.Context, t datasourcestore.UpstreamTarget, qErr error, hadSuccess bool) {
	if j.notify == nil {
		return
	}
	var captchaErr RPACaptchaError
	var authErr RPAAuthExpiredError
	var alertType string
	switch {
	case errors.As(qErr, &captchaErr):
		alertType = alertTypeCaptcha
	case errors.As(qErr, &authErr):
		alertType = alertTypeAuthExpired
	case hadSuccess:
		alertType = alertTypeQueryFailed
	default:
		return // 从未成功的新站点，通用失败不报
	}
	ok, seq := j.allowAlert(ctx, t.ID, alertType)
	if !ok {
		return
	}
	// 告警外发到钉钉群，用别名脱敏（设了别名就不露真实供应商）；本地日志仍记真实名便于排障。
	shown := displayName(t)
	var md string
	switch alertType {
	case alertTypeCaptcha:
		md = alert.CaptchaMarkdown(shown, captchaErr.SiteURL, seq)
	case alertTypeAuthExpired:
		md = alert.AuthExpiredMarkdown(shown, authErr.SiteURL, seq)
	default:
		md = alert.QueryFailedMarkdown(shown, qErr.Error(), seq)
	}
	if err := j.notify.Send(ctx, md); err != nil && j.logger != nil {
		j.logger.Warn("alert send failed", "target", t.Name, "type", alertType, "err", err)
	}
}

// alertBalance 成功分支余额告警：ok→Resolve；below→gate 决定发不发。
func (j *PollJob) alertBalance(ctx context.Context, t datasourcestore.UpstreamTarget, bal float64) {
	cur := StateOf(bal, t.Threshold)
	if cur == stateOK {
		if j.gate != nil {
			j.gate.Resolve(ctx, t.ID, alertTypeBalance)
		}
		return
	}
	if j.notify == nil {
		return
	}
	ok, seq := j.allowAlert(ctx, t.ID, alertTypeBalance)
	if !ok {
		return
	}
	if err := j.notify.Send(ctx, alert.BalanceMarkdown(displayName(t), bal, t.Threshold, seq)); err != nil && j.logger != nil {
		j.logger.Warn("upstream alert send failed", "target", t.Name, "err", err)
	}
}

// allowAlert gate 未注入（旧构造路径/部分测试）时放行，seq=0 不加尾注。
func (j *PollJob) allowAlert(ctx context.Context, targetID int64, alertType string) (bool, int) {
	if j.gate == nil {
		return true, 0
	}
	return j.gate.Allow(ctx, targetID, alertType)
}

// queryBalance 按站点类型分发余额抓取：rpa 走 CDP（BaseURL=余额页，SK=适配器名），
// kimi/sub2api/teamo/kiro/tinsura 走各自官方 API，其余走通用 HTTP API（queryFn）。
// RPA 抓取函数未注入时显式报错，便于定位配置缺失。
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

	// Kimi 官方 API 分支
	if t.SiteType == "kimi" {
		bal, err := QueryBalanceKimi(ctx, t.BaseURL, t.SK, t.UserID)
		if err != nil {
			return RPASnapshot{}, err
		}
		return RPASnapshot{Balance: bal}, nil
	}

	// sub2api 官方 API 分支：只填余额，消耗字段留 nil。
	// 上游 /v1/usage 的 usage.* 是本 Key 维度而非账户级，填进去会让累计消耗断崖归零，
	// 故交由展示层按余额差值推算（RPASnapshot 消耗字段的 nil 语义即「未抓到，回退推算」）。
	if t.SiteType == "sub2api" {
		bal, err := QueryBalanceSub2API(ctx, t.BaseURL, t.SK, t.UserID)
		if err != nil {
			return RPASnapshot{}, err
		}
		return RPASnapshot{Balance: bal}, nil
	}

	// TeamoRouter 官方开放接口分支：同 sub2api，消耗字段是 Key 维度不可用，留 nil。
	if t.SiteType == "teamo" {
		bal, err := QueryBalanceTeamo(ctx, t.BaseURL, t.SK, t.UserID)
		if err != nil {
			return RPASnapshot{}, err
		}
		return RPASnapshot{Balance: bal}, nil
	}

	// 自建 kiro 号池分支：汇总各坑位可用额度，号池不给账户级消耗，消耗字段留 nil。
	if t.SiteType == "kiro" {
		bal, err := QueryBalanceKiro(ctx, t.BaseURL, t.SK, t.UserID)
		if err != nil {
			return RPASnapshot{}, err
		}
		return RPASnapshot{Balance: bal}, nil
	}

	// tinsura（万数）Management API 分支：取账户级可用余额，该站无账户级消耗端点，消耗字段留 nil。
	if t.SiteType == "tinsura" {
		bal, err := QueryBalanceTinsura(ctx, t.BaseURL, t.SK, t.UserID)
		if err != nil {
			return RPASnapshot{}, err
		}
		return RPASnapshot{Balance: bal}, nil
	}

	// 默认：new-api 等 /api/user/self 口径的类型
	bal, err := j.queryFn(ctx, t.BaseURL, t.SK, t.UserID)
	if err != nil {
		return RPASnapshot{}, err
	}
	return RPASnapshot{Balance: bal}, nil
}

// queryBalanceWithRetry RPA 类型站点查询包装，失败时自动重试最多 maxRetries 次。
// 所有尝试均失败后返回最后一次错误。每次重试记录 warn 日志。
func (j *PollJob) queryBalanceWithRetry(ctx context.Context, t datasourcestore.UpstreamTarget, maxRetries int) (RPASnapshot, error) {
	if t.SiteType != "rpa" {
		// 非 RPA 类型走原逻辑，不重试
		return j.queryBalance(ctx, t)
	}

	// RPA 类型：重试逻辑
	var lastErr error
	for attempt := 1; attempt <= maxRetries; attempt++ {
		snap, err := j.queryBalance(ctx, t)
		if err == nil {
			if attempt > 1 && j.logger != nil {
				j.logger.Info("rpa query succeeded after retry", "target", t.Name, "attempt", attempt)
			}
			return snap, nil
		}
		lastErr = err
		if j.logger != nil {
			j.logger.Warn("rpa query failed, will retry", "target", t.Name, "attempt", attempt, "max", maxRetries, "err", err)
		}
		// 最后一次失败不等待
		if attempt < maxRetries {
			// 简单固定间隔 500ms，避免瞬时重试打满上游
			select {
			case <-ctx.Done():
				return RPASnapshot{}, ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		}
	}
	return RPASnapshot{}, lastErr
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
