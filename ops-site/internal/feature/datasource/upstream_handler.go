package datasource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// queryFunc 是上游余额查询函数签名（Task 7 的 QueryBalance 满足此签名）。
type queryFunc func(ctx context.Context, baseURL, sk string, userID int64) (float64, error)

// upstreamHandler 上游站点前台 API（只读本地库 + target CRUD + 测试连接 + 导入）。
type upstreamHandler struct {
	store       *datasourcestore.Store
	queryFn     queryFunc
	rpaFn       rpaQueryFunc // 可选，rpa 站点测试连接走 CDP 抓取
	rpaCDPURL   string       // CDP 端点（HTTP 基址）
	poll        upstreamPoller // 可选，Create/ImportCommit 成功后触发即时余额采集
	consumePoll upstreamPoller // 可选，Create/ImportCommit 成功后触发即时消耗采集
	hasPerm     func(r *http.Request, permID, requiredLevel string) bool
}

// upstreamPoller 抽象 Task 7 的 PollJob，避免本任务反向依赖尚未存在的具体类型。
type upstreamPoller interface {
	PollByID(ctx context.Context, id int64)
}

// newUpstreamHandler 构造 handler。
func newUpstreamHandler(store *datasourcestore.Store, queryFn queryFunc) *upstreamHandler {
	return &upstreamHandler{store: store, queryFn: queryFn}
}

func (h *upstreamHandler) withPerm(fn func(r *http.Request, permID, requiredLevel string) bool) {
	h.hasPerm = fn
}

// withRPA 注入 rpa 抓取函数与 CDP 端点（feature.go 构造后调用），供 TestConn 对 rpa 站点走 CDP。
func (h *upstreamHandler) withRPA(fn rpaQueryFunc, cdpURL string) {
	h.rpaFn = fn
	h.rpaCDPURL = cdpURL
}

// withPoll 注入余额采集 job（feature.go 在构造后调用）。
func (h *upstreamHandler) withPoll(p upstreamPoller) { h.poll = p }

// withConsumePoll 注入消耗采集 job（feature.go 构造后调用），供 Create 成功后即时采集。
func (h *upstreamHandler) withConsumePoll(p upstreamPoller) { h.consumePoll = p }

// upstreamTargetView 是列表行视图。
type upstreamTargetView struct {
	ID            int64    `json:"id"`
	Name          string   `json:"name"`
	BaseURLMasked string   `json:"base_url_masked"`
	SKMasked      string   `json:"sk_masked"`
	Threshold     float64  `json:"threshold"`
	Enabled       bool     `json:"enabled"`
	Balance       *float64 `json:"balance"` // 最近成功余额；nil=无数据
	State         string   `json:"state"`   // ok/below/unknown
	TodayConsumed float64  `json:"today_consumed"`
	Last7Consumed float64  `json:"last7_consumed"`
	MonthConsumed float64  `json:"month_consumed"`
	TotalConsumed float64  `json:"total_consumed"`
	LastChecked   int64    `json:"last_checked"`
	UserID        int64    `json:"user_id"`
	ContactType   string   `json:"contact_type"`
	Contact       string   `json:"contact"`
	InvoiceType   string   `json:"invoice_type"`
	StarMarked    bool     `json:"star_marked"`
	SiteType      string   `json:"site_type"`
	RPACurrency   string   `json:"rpa_currency"`
	RPAAdapter    string   `json:"rpa_adapter"` // rpa 站点适配器名（明文，不敏感）；非 rpa 为空
	// Alias 渠道别名原文，仅登记页视图下发（供编辑表单与副标展示）；监控页视图恒为空。
	Alias string `json:"alias,omitempty"`
	// Alerts 活跃告警收敛摘要（供监控页展示告警态/确认按钮）；无告警时省略。
	Alerts []alertStateSummary `json:"alerts,omitempty"`
}

// alertStateSummary 是一条活跃告警的收敛摘要（List 接口带出，监控页零额外请求）。
type alertStateSummary struct {
	Type      string `json:"type"`
	SentCount int    `json:"sent_count"`
	Acked     bool   `json:"acked"`
	LastAt    int64  `json:"last_at"`
}

// sumConsumeWindows 用 date 字符串比较把升序按天消耗行分到今日/近7日/本月三窗累加。
func sumConsumeWindows(rows []datasourcestore.DailyConsumeRow, today, monthStart, last7Start string) (todayC, last7C, monthC float64) {
	for _, r := range rows {
		if r.Date > today {
			continue
		}
		if r.Date >= monthStart {
			monthC += r.QuotaUSD
		}
		if r.Date >= last7Start {
			last7C += r.QuotaUSD
		}
		if r.Date == today {
			todayC += r.QuotaUSD
		}
	}
	return
}

// mergeConsumeDays 按日期合并来源，精确消耗优先（零值也是有效记录）。
func mergeConsumeDays(precise []datasourcestore.DailyConsumeRow, local []datasourcestore.UpstreamDailyRow) []datasourcestore.DailyConsumeRow {
	byDate := make(map[string]float64, len(precise)+len(local))
	for _, d := range local {
		byDate[d.Date] = d.Consumed
	}
	for _, d := range precise {
		byDate[d.Date] = d.QuotaUSD
	}
	rows := make([]datasourcestore.DailyConsumeRow, 0, len(byDate))
	for date, quota := range byDate {
		rows = append(rows, datasourcestore.DailyConsumeRow{Date: date, QuotaUSD: quota})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Date < rows[j].Date })
	return rows
}

// maskBaseURL 保留 scheme 与顶级域名(TLD)，其余主机部分替换为 ***，避免暴露站点身份。
func maskBaseURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return rawURL
	}
	parts := strings.Split(u.Hostname(), ".")
	var host string
	if len(parts) <= 1 {
		host = "***"
	} else {
		host = "***." + parts[len(parts)-1]
	}
	if u.Port() != "" {
		host += ":" + u.Port()
	}
	return u.Scheme + "://" + host
}

// displayName 是站点对外展示名：设了渠道别名就只露别名，否则用真实站点名。
// 用于余额监控页与钉钉告警文案，避免把真实供应商身份暴露给非登记场景。
func displayName(t datasourcestore.UpstreamTarget) string {
	if a := t.AliasOrEmpty(); a != "" {
		return a
	}
	return t.Name
}

// nowSecUpstream 返回当前秒级 unix。
func nowSecUpstream() int64 { return time.Now().Unix() }

// dayStringUpstream 把秒级 unix 转本地时区 YYYY-MM-DD。
func dayStringUpstream(sec int64) string {
	return time.Unix(sec, 0).Format("2006-01-02")
}

// List GET /api/upstream/targets[?view=monitor]
// view=monitor 为余额监控页视图：只返回启用站点，站点名换成别名、rpa 地址一并打码，不下发别名原文。
// 缺省为上游站点登记页视图：真实站点名 + 别名原文 + rpa 地址明文（供编辑核对）。
func (h *upstreamHandler) List(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	monitorView := r.URL.Query().Get("view") == "monitor"
	if h.hasPerm != nil && !h.hasPerm(r, "datasource-upstream", "read") {
		monitorView = true
	}
	var (
		targets []datasourcestore.UpstreamTarget
		err     error
	)
	if monitorView {
		targets, err = h.store.ListEnabledUpstream(ctx)
	} else {
		targets, err = h.store.ListAllUpstream(ctx)
	}
	if err != nil {
		writeUpstreamErr(w, http.StatusInternalServerError, err)
		return
	}
	today := dayStringUpstream(nowSecUpstream())
	views := make([]upstreamTargetView, 0, len(targets))
	for _, t := range targets {
		views = append(views, h.buildTargetView(ctx, t, today, monitorView))
	}
	writeJSON(w, http.StatusOK, map[string]any{"targets": views})
}

// Export GET /api/upstream/export 导出全量上游站点业务快照（xlsx）。
func (h *upstreamHandler) Export(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	targets, err := h.store.ListAllUpstream(ctx)
	if err != nil {
		writeUpstreamErr(w, http.StatusInternalServerError, err)
		return
	}
	today := dayStringUpstream(nowSecUpstream())
	views := make([]upstreamTargetView, 0, len(targets))
	for _, t := range targets {
		// 导出是登记态业务快照（可回导），用真实站点名 + 别名独立列，不走监控页脱敏。
		views = append(views, h.buildTargetView(ctx, t, today, false))
	}
	buf, err := exportXLSX(views)
	if err != nil {
		writeUpstreamErr(w, http.StatusInternalServerError, err)
		return
	}
	stamp := time.Now().Format("20060102_150405")
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="upstream_targets_`+stamp+`.xlsx"`)
	_, _ = w.Write(buf)
}

// buildTargetView 拼装单个 target 的列表视图（最近余额/状态/今日消耗/趋势）。
// monitorView=true 走余额监控页脱敏：名称用别名、rpa 余额页地址一并打码、不下发别名原文。
func (h *upstreamHandler) buildTargetView(ctx context.Context, t datasourcestore.UpstreamTarget, today string, monitorView bool) upstreamTargetView {
	v := upstreamTargetView{
		ID: t.ID, Name: t.Name, BaseURLMasked: maskBaseURL(t.BaseURL), SKMasked: maskSK(t.SK),
		Threshold: t.Threshold, Enabled: t.Enabled, State: "unknown",
		UserID: t.UserID, ContactType: t.ContactType, Contact: t.Contact, InvoiceType: t.InvoiceType,
		StarMarked: t.StarMarked, SiteType: t.SiteType, RPACurrency: t.RPACurrency,
	}
	// rpa 站点：sk=适配器名，不敏感，明文透出供前端展示与编辑。
	// base_url=余额页全路径，会暴露供应商身份，故只在登记页视图明文，监控页保持打码。
	if t.SiteType == "rpa" {
		v.SKMasked = t.SK
		v.RPAAdapter = t.SK
		if !monitorView {
			v.BaseURLMasked = t.BaseURL
		}
	}
	if monitorView {
		v.Name = displayName(t)
	} else {
		v.Alias = t.AliasOrEmpty()
	}
	var lastHist datasourcestore.UpstreamHistory
	var haveLast bool
	if last, ok, _ := h.store.UpstreamLastSuccess(ctx, t.ID); ok {
		b := last.Balance
		v.Balance = &b
		v.State = StateOf(b, t.Threshold)
		v.LastChecked = last.CheckedAt
		lastHist, haveLast = last, true
	}
	day, err := time.Parse("2006-01-02", today)
	if err != nil {
		day = time.Now()
	}
	monthStart := day.Format("2006-01") + "-01"
	last7Start := day.AddDate(0, 0, -6).Format("2006-01-02")
	fromDate := monthStart
	if last7Start < fromDate {
		fromDate = last7Start
	}
	// 精确消耗按日期覆盖余额降幅推算（包括精确值为 0 的日期）。
	// 两个来源独立读取，一方不可用时仍保留另一方的数据。
	precise, _ := h.store.ConsumeWindowSince(ctx, t.ID, fromDate)
	local, _ := h.store.UpstreamDailySince(ctx, t.ID, fromDate)
	rows := mergeConsumeDays(precise, local)
	v.TodayConsumed, v.Last7Consumed, v.MonthConsumed = sumConsumeWindows(rows, today, monthStart, last7Start)
	if total, ok, _ := h.store.GetConsumeTotal(ctx, t.ID); ok {
		v.TotalConsumed = total
	}
	// RPA 页面直抓消耗优先于余额差推算：抓到哪个字段覆盖哪个列（按就近映射）。
	if haveLast {
		if lastHist.ScrapedToday != nil {
			v.TodayConsumed = *lastHist.ScrapedToday
		}
		if lastHist.ScrapedWeek != nil {
			v.Last7Consumed = *lastHist.ScrapedWeek
		}
		if lastHist.ScrapedMonth != nil {
			v.MonthConsumed = *lastHist.ScrapedMonth
		}
		if lastHist.ScrapedTotal != nil {
			v.TotalConsumed = *lastHist.ScrapedTotal
		}
	}
	if states, err := h.store.ListAlertStates(ctx, t.ID); err == nil {
		for _, a := range states {
			v.Alerts = append(v.Alerts, alertStateSummary{
				Type: a.AlertType, SentCount: a.SentCount, Acked: a.Acked, LastAt: a.LastAt})
		}
	}
	return v
}

type upstreamTargetReq struct {
	Name        string  `json:"name"`
	BaseURL     string  `json:"base_url"`
	SK          string  `json:"sk"`
	Threshold   float64 `json:"threshold"`
	Enabled     bool    `json:"enabled"`
	UserID      int64   `json:"user_id"`
	ContactType string  `json:"contact_type"`
	Contact     string  `json:"contact"`
	InvoiceType string  `json:"invoice_type"`
	StarMarked  bool    `json:"star_marked"`
	SiteType    string  `json:"site_type"`
	RPACurrency string  `json:"rpa_currency"`
	// Alias 指针语义：字段缺省 → nil → 保留原别名（供只改开关等局部更新用）；
	// 显式给空串 → 清除别名；给非空串 → 设置别名。
	Alias *string `json:"alias"`
}

// Create POST /api/upstream/targets
func (h *upstreamHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req upstreamTargetReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeUpstreamErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Name == "" || req.BaseURL == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "name 与 base_url 必填", "code": "invalid_param"})
		return
	}
	// SK 校验分流：rpa 站点用 SK 存适配器名，必须是已知适配器；其余类型 SK 是真上游密钥，非空即可。
	if req.SiteType == "rpa" {
		if _, ok := lookupRPAAdapter(req.SK); !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "rpa 站点的适配器无效（sk 字段须为已知适配器名）", "code": "invalid_param"})
			return
		}
	} else if req.SK == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "sk required for new upstream", "code": "invalid_param"})
		return
	}
	id, err := h.store.CreateUpstream(r.Context(), datasourcestore.UpstreamTarget{
		Name: req.Name, BaseURL: req.BaseURL, SK: req.SK, Threshold: req.Threshold, Enabled: req.Enabled,
		UserID: req.UserID, ContactType: req.ContactType, Contact: req.Contact, InvoiceType: req.InvoiceType,
		StarMarked: req.StarMarked, SiteType: req.SiteType, RPACurrency: req.RPACurrency, Alias: req.Alias,
	})
	if err != nil {
		writeUpstreamErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id})
	if h.poll != nil && req.Enabled {
		go h.poll.PollByID(context.Background(), id)
	}
	if h.consumePoll != nil && req.Enabled {
		go h.consumePoll.PollByID(context.Background(), id)
	}
}

// Update PUT /api/upstream/targets/{id}
func (h *upstreamHandler) Update(w http.ResponseWriter, r *http.Request) {
	id, err := upstreamPathID(r)
	if err != nil {
		writeUpstreamErr(w, http.StatusBadRequest, err)
		return
	}
	var req upstreamTargetReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeUpstreamErr(w, http.StatusBadRequest, err)
		return
	}
	// SK 为空表示不改；store 层 upstreamSKForUpdate 会保留原密文/nonce，与运营站点 UpsertOperate 同构。
	// threshold/contact*/invoice_type 不在此落库——它们属于 ds_balance_monitor_config，走 /api/monitor/config/{id}。
	// 纯 UPDATE 语义：行不存在时 store 返回 ErrUpstreamNotFound，映射 404（避免带新 SK 更新不存在 id 静默成功）。
	err = h.store.UpdateUpstream(r.Context(), datasourcestore.UpstreamTarget{
		ID: id, Name: req.Name, BaseURL: req.BaseURL, SK: req.SK, Enabled: req.Enabled, UserID: req.UserID,
		StarMarked: req.StarMarked, SiteType: req.SiteType, RPACurrency: req.RPACurrency, Alias: req.Alias,
	})
	if errors.Is(err, datasourcestore.ErrUpstreamNotFound) {
		writeUpstreamErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeUpstreamErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// Delete DELETE /api/upstream/targets/{id}
func (h *upstreamHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := upstreamPathID(r)
	if err != nil {
		writeUpstreamErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.store.DeleteUpstream(r.Context(), id); err != nil {
		writeUpstreamErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// Trend GET /api/upstream/targets/{id}/trend
func (h *upstreamHandler) Trend(w http.ResponseWriter, r *http.Request) {
	id, err := upstreamPathID(r)
	if err != nil {
		writeUpstreamErr(w, http.StatusBadRequest, err)
		return
	}
	ctx := r.Context()
	t, err := h.store.GetUpstream(ctx, id)
	if err != nil {
		writeUpstreamErr(w, http.StatusNotFound, err)
		return
	}
	daily, _ := h.store.UpstreamDailySince(ctx, id, dayStringUpstream(nowSecUpstream()-7*86400))
	hist, _ := h.store.UpstreamHistorySince(ctx, id, nowSecUpstream()-7*86400)
	writeJSON(w, http.StatusOK, buildTrendResp(t, daily, hist, h.lastBalance(ctx, id)))
}

// lastBalance 取最近成功余额（无则 0）。
func (h *upstreamHandler) lastBalance(ctx context.Context, id int64) float64 {
	if last, ok, _ := h.store.UpstreamLastSuccess(ctx, id); ok {
		return last.Balance
	}
	return 0
}

// trendPoint 是趋势图上的一个采集点。
type trendPoint struct {
	TS      int64   `json:"ts"`
	Balance float64 `json:"balance"`
}

// buildTrendResp 拼装 Trend 响应体：日均消耗 = 近 7 日 daily.Consumed 均值，days_left = 当前余额/日均消耗。
func buildTrendResp(t datasourcestore.UpstreamTarget, daily []datasourcestore.UpstreamDailyRow, hist []datasourcestore.UpstreamHistory, curBal float64) map[string]any {
	var sum float64
	var n int
	for _, d := range daily {
		sum += d.Consumed
		n++
	}
	var avgDaily float64
	var daysLeft *float64
	if n > 0 {
		avgDaily = sum / float64(n)
		if avgDaily > 0 {
			dl := curBal / avgDaily
			daysLeft = &dl
		}
	}
	var todayConsumed float64
	if len(daily) > 0 {
		todayConsumed = daily[len(daily)-1].Consumed
	}
	pts := make([]trendPoint, 0, len(hist))
	for _, p := range hist {
		pts = append(pts, trendPoint{TS: p.CheckedAt, Balance: p.Balance})
	}
	return map[string]any{
		// trend 只被余额监控页调用，故名称走别名脱敏。
		"name":            displayName(t),
		"current_balance": curBal,
		"today_consumed":  todayConsumed,
		"avg_daily":       avgDaily,
		"days_left":       daysLeft,
		"daily":           daily,
		"history":         pts,
	}
}

// TestConn POST /api/upstream/test-connection
func (h *upstreamHandler) TestConn(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID                int64  `json:"id"`
		BaseURL           string `json:"base_url"`
		SK                string `json:"sk"`
		UserID            int64  `json:"user_id"`
		SiteType          string `json:"site_type"`
		LoginURLPattern   string `json:"login_url_pattern"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeUpstreamErr(w, http.StatusBadRequest, err)
		return
	}
	// 无「数据源 · 上游站点」写权限（例如仅有「余额监控 · 渠道余额」权限）时，
	// 仅允许按已登记 ID 刷新，禁止自定义外部 URL/SK 探测且返回打码地址。
	monitorOnly := h.hasPerm != nil && !h.hasPerm(r, "datasource-upstream", "write")
	if monitorOnly {
		if req.ID <= 0 || strings.TrimSpace(req.BaseURL) != "" || strings.TrimSpace(req.SK) != "" || strings.TrimSpace(req.LoginURLPattern) != "" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
	}
	// 空字段从库补全，并记录哪些字段用的是已保存值（供前端明示测试目标，避免"留空测的是旧值"却误以为测的是新输入）。
	usedSavedURL := false
	if req.ID > 0 && (req.BaseURL == "" || req.SK == "" || req.UserID == 0 || req.SiteType == "" || req.LoginURLPattern == "") {
		if t, err := h.store.GetUpstream(r.Context(), req.ID); err == nil {
			if req.BaseURL == "" {
				req.BaseURL = t.BaseURL
				usedSavedURL = true
			}
			if req.SK == "" {
				req.SK = t.SK
			}
			if req.UserID == 0 {
				req.UserID = t.UserID
			}
			if req.SiteType == "" {
				req.SiteType = t.SiteType
			}
			if req.LoginURLPattern == "" {
				req.LoginURLPattern = t.LoginURLPattern
			}
		}
	}
	bal, err := h.testConnQuery(r.Context(), req.SiteType, req.BaseURL, req.SK, req.UserID, req.LoginURLPattern)
	respURL := req.BaseURL
	if monitorOnly {
		respURL = maskBaseURL(req.BaseURL)
	}
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "error": err.Error(),
			"base_url": respURL, "used_saved_url": usedSavedURL,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "balance": bal,
		"base_url": respURL, "used_saved_url": usedSavedURL,
	})
}

// RPAAdapters GET /api/upstream/rpa-adapters 返回内置适配器名列表（供前端下拉）。
func (h *upstreamHandler) RPAAdapters(w http.ResponseWriter, r *http.Request) {
	names := rpaAdapterNames()
	sort.Strings(names)
	writeJSON(w, http.StatusOK, map[string]any{"adapters": names})
}

// TestCDP POST /api/upstream/test-cdp 测试CDP连接和浏览器健康状态。
// 请求体：{"endpoint": "http://127.0.0.1:9222"}
// 响应：{"ok": true, "browser_version": "...", "ws_url": "ws://...", "active_tabs": 3}
//       或 {"ok": false, "error": "连接失败原因"}
func (h *upstreamHandler) TestCDP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Endpoint string `json:"endpoint"` // CDP HTTP端点，如 http://127.0.0.1:9222
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求格式错误"})
		return
	}
	if req.Endpoint == "" {
		req.Endpoint = h.rpaCDPURL // 回退到配置的默认CDP端点
	}
	if req.Endpoint == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "未配置CDP端点"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	health, err := probeCDPHealth(ctx, req.Endpoint)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error(), "endpoint": req.Endpoint})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"endpoint":        req.Endpoint,
		"browser_version": health.BrowserVersion,
		"ws_url":          health.WebSocketURL,
		"user_agent":      health.UserAgent,
		"active_tabs":     health.ActiveTabs,
	})
}

// testConnQuery 按站点类型分流测试连接：rpa 走 CDP（baseURL=余额页、sk=适配器名），
// kimi 走官方 API（baseURL 忽略），其余走 HTTP。分流规则须与 PollJob.queryBalance 保持一致。
func (h *upstreamHandler) testConnQuery(ctx context.Context, siteType, baseURL, sk string, userID int64, loginURLPattern string) (float64, error) {
	if siteType == "rpa" {
		if h.rpaFn == nil {
			return 0, fmt.Errorf("rpa 抓取未启用")
		}
		snap, err := h.rpaFn(ctx, h.rpaCDPURL, baseURL, sk, loginURLPattern)
		if err != nil {
			return 0, err
		}
		return snap.Balance, nil
	}
	if siteType == "kimi" {
		return QueryBalanceKimi(ctx, baseURL, sk, userID)
	}
	if siteType == "sub2api" {
		return QueryBalanceSub2API(ctx, baseURL, sk, userID)
	}
	if siteType == "teamo" {
		return QueryBalanceTeamo(ctx, baseURL, sk, userID)
	}
	if siteType == "kiro" {
		return QueryBalanceKiro(ctx, baseURL, sk, userID)
	}
	if siteType == "tinsura" {
		return QueryBalanceTinsura(ctx, baseURL, sk, userID)
	}
	return h.queryFn(ctx, baseURL, sk, userID)
}

// maxUpstreamUploadBytes 限制导入上传体积（10MB）。
const maxUpstreamUploadBytes = 10 << 20

// ImportTemplate GET /api/upstream/import/template 下载空模板（xlsx）。
func (h *upstreamHandler) ImportTemplate(w http.ResponseWriter, _ *http.Request) {
	buf, err := importTemplateXLSX()
	if err != nil {
		writeUpstreamErr(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="upstream_import_template.xlsx"`)
	_, _ = w.Write(buf)
}

// parseUpload 从 multipart 表单解析上传文件（仅支持 xlsx）。
func (h *upstreamHandler) parseUpload(r *http.Request) ([]ImportRow, []string, error) {
	r.Body = http.MaxBytesReader(nil, r.Body, maxUpstreamUploadBytes)
	if err := r.ParseMultipartForm(maxUpstreamUploadBytes); err != nil {
		return nil, nil, err
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	if !strings.HasSuffix(strings.ToLower(header.Filename), ".xlsx") {
		return nil, []string{"仅支持 xlsx 文件"}, nil
	}
	rows, errs := parseImportXLSX(file)
	return rows, errs, nil
}

// upstreamImportRowView 是预览/确认回显的单行（SK 已打码，绝不含明文）。
type upstreamImportRowView struct {
	Name      string  `json:"name"`
	BaseURL   string  `json:"base_url"`
	UserID    int64   `json:"user_id"`
	Threshold float64 `json:"threshold"`
	Enabled   bool    `json:"enabled"`
	Action    string  `json:"action"` // insert | update
	// Alias 透传导入行的别名意图：null=该列缺失（保留原值），""=清除，非空=设置。
	Alias *string `json:"alias"`
}

func (h *upstreamHandler) existingNames(ctx context.Context) (map[string]bool, error) {
	targets, err := h.store.ListAllUpstream(ctx)
	if err != nil {
		return nil, err
	}
	set := make(map[string]bool, len(targets))
	for _, t := range targets {
		set[t.Name] = true
	}
	return set, nil
}

// ImportPreview POST /api/upstream/import/preview 解析上传 → 统计 + 打码回显。
func (h *upstreamHandler) ImportPreview(w http.ResponseWriter, r *http.Request) {
	rows, parseErrs, err := h.parseUpload(r)
	if err != nil {
		writeUpstreamErr(w, http.StatusBadRequest, err)
		return
	}
	existing, err := h.existingNames(r.Context())
	if err != nil {
		writeUpstreamErr(w, http.StatusInternalServerError, err)
		return
	}
	pre := diffPreview(rows, existing)
	pre.Errors = append(pre.Errors, parseErrs...)
	views := make([]upstreamImportRowView, 0, len(rows))
	for _, row := range rows {
		action := "insert"
		if existing[row.Name] {
			action = "update"
		}
		views = append(views, upstreamImportRowView{
			Name: row.Name, BaseURL: row.BaseURL, UserID: row.UserID,
			Threshold: row.Threshold, Enabled: row.Enabled, Action: action, Alias: row.Alias,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"preview": pre, "rows": views})
}

// ImportCommit POST /api/upstream/import/commit 按 name upsert（逐行收集错误）。
func (h *upstreamHandler) ImportCommit(w http.ResponseWriter, r *http.Request) {
	rows, parseErrs, err := h.parseUpload(r)
	if err != nil {
		writeUpstreamErr(w, http.StatusBadRequest, err)
		return
	}
	ctx := r.Context()
	nameToID, err := h.upstreamNameIndex(ctx)
	if err != nil {
		writeUpstreamErr(w, http.StatusInternalServerError, err)
		return
	}
	inserted, updated, touchedIDs, errs := h.commitRows(ctx, rows, nameToID, parseErrs)
	writeJSON(w, http.StatusOK, map[string]any{
		"inserted": inserted, "updated": updated, "errors": errs,
	})
	// 对本次新增/更新的启用站点立即采集一次，不必等轮询周期。
	if h.poll != nil {
		for _, id := range touchedIDs {
			go h.poll.PollByID(context.Background(), id)
		}
	}
	if h.consumePoll != nil {
		for _, id := range touchedIDs {
			go h.consumePoll.PollByID(context.Background(), id)
		}
	}
}

func (h *upstreamHandler) upstreamNameIndex(ctx context.Context) (map[string]int64, error) {
	targets, err := h.store.ListAllUpstream(ctx)
	if err != nil {
		return nil, err
	}
	nameToID := make(map[string]int64, len(targets))
	for _, t := range targets {
		nameToID[t.Name] = t.ID
	}
	return nameToID, nil
}

// commitRows 逐行 upsert（by name），返回新增/更新计数、需即时采集的 id、错误清单。
func (h *upstreamHandler) commitRows(ctx context.Context, rows []ImportRow, nameToID map[string]int64, parseErrs []string) (inserted, updated int, touchedIDs []int64, errs []string) {
	errs = append([]string(nil), parseErrs...)
	for _, row := range rows {
		if id, ok := nameToID[row.Name]; ok {
			// SK 留空：store 层保留原密钥不变（导入不涉及 SK）。
			// SiteType/RPACurrency 空值也由 store 保留原值，非空则回写（支持导出文件回导类型/币种）。
			if uerr := h.store.UpdateUpstream(ctx, datasourcestore.UpstreamTarget{
				ID: id, Name: row.Name, BaseURL: row.BaseURL, SK: "",
				Enabled: row.Enabled, UserID: row.UserID,
				SiteType: row.SiteType, RPACurrency: row.RPACurrency, Alias: row.Alias,
			}); uerr != nil {
				errs = append(errs, "更新「"+row.Name+"」失败: "+uerr.Error())
				continue
			}
			updated++
			if merr := h.store.UpsertMonitorConfig(ctx, datasourcestore.MonitorConfig{
				TargetID: id, Threshold: row.Threshold, ContactType: row.ContactType,
				Contact: row.Contact, InvoiceType: row.InvoiceType,
			}); merr != nil {
				errs = append(errs, "写监控配置「"+row.Name+"」失败: "+merr.Error())
			}
			if row.Enabled {
				touchedIDs = append(touchedIDs, id)
			}
			continue
		}
		// 新增站点必须有真实地址：打码地址（被解析层置空）不能建新站。
		if row.BaseURL == "" {
			errs = append(errs, "新增「"+row.Name+"」失败: 接口地址为打码值或为空，无法新建（请填写真实地址）")
			continue
		}
		// 新增站点 SK 留空，需用户后续到编辑页补录后才能采集余额。
		// RPA 站点的适配器名存于 SK，导入不含 SK，故新建的 RPA 站点适配器为空，
		// 需用户到编辑页补选适配器；这里保留其类型与币种，便于识别。
		newID, cerr := h.store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{
			Name: row.Name, BaseURL: row.BaseURL, SK: "",
			Enabled: row.Enabled, UserID: row.UserID,
			SiteType: row.SiteType, RPACurrency: row.RPACurrency, Alias: row.Alias,
		})
		if cerr != nil {
			errs = append(errs, "新增「"+row.Name+"」失败: "+cerr.Error())
			continue
		}
		inserted++
		if merr := h.store.UpsertMonitorConfig(ctx, datasourcestore.MonitorConfig{
			TargetID: newID, Threshold: row.Threshold, ContactType: row.ContactType,
			Contact: row.Contact, InvoiceType: row.InvoiceType,
		}); merr != nil {
			errs = append(errs, "写监控配置「"+row.Name+"」失败: "+merr.Error())
		}
		if row.Enabled {
			touchedIDs = append(touchedIDs, newID)
		}
	}
	return inserted, updated, touchedIDs, errs
}

func upstreamPathID(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PathValue("id"), 10, 64)
}

func writeUpstreamErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]any{"error": err.Error(), "code": "upstream_error"})
}

// ManualExtractRPA POST /api/upstream/manual-extract-rpa 手动触发指定 RPA 站点的抽取（用于诊断）。
// 请求体：{"name": "站点名称"}
// 响应：{"ok": true, "balance": 127.83, "today": 3.28, ...} 或 {"ok": false, "error": "..."}
func (h *upstreamHandler) ManualExtractRPA(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求格式错误"})
		return
	}
	if req.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "站点名称不能为空"})
		return
	}

	// 从数据库查找该站点配置
	targets, err := h.store.ListAllUpstream(r.Context())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": fmt.Sprintf("查询站点失败: %v", err)})
		return
	}

	var target *datasourcestore.UpstreamTarget
	for i := range targets {
		if targets[i].Name == req.Name && targets[i].SiteType == "rpa" {
			target = &targets[i]
			break
		}
	}

	if target == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": fmt.Sprintf("未找到 RPA 站点: %s", req.Name)})
		return
	}

	// 执行 RPA 抽取
	if h.rpaFn == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "RPA 抓取未启用"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	snap, err := h.rpaFn(ctx, h.rpaCDPURL, target.BaseURL, target.SK, target.LoginURLPattern)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	result := map[string]any{
		"ok":      true,
		"balance": snap.Balance,
	}
	if snap.Today != nil {
		result["today"] = *snap.Today
	}
	if snap.Week != nil {
		result["week"] = *snap.Week
	}
	if snap.Month != nil {
		result["month"] = *snap.Month
	}
	if snap.Total != nil {
		result["total"] = *snap.Total
	}

	writeJSON(w, http.StatusOK, result)
}
