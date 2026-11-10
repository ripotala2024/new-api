package tokenaggr

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// Handler 持有按 station 取上游客户端的工厂 + 审计写入口（可为 nil）。
type Handler struct {
	upstream func(stationID string) upstream.Upstream
	audit    func(featureID, detail string, r *http.Request)
}

// New 构造 tokenaggr handler。
func New(up func(stationID string) upstream.Upstream, audit func(string, string, *http.Request)) *Handler {
	return &Handler{upstream: up, audit: audit}
}

// Query GET /f/tokenaggr/api/query?station=cn&keyword=&token=&username=&group=&status=&p=&page_size=
// 无过滤走 TokenList，有过滤走 TokenSearch，代理主站官方 REST（key 已脱敏）。
func (h *Handler) Query(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := parseTokenFilter(q)
	page, _ := strconv.Atoi(q.Get("p"))
	if page <= 0 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(q.Get("page_size"))
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}

	up := h.resolveUpstream(w, q.Get("station"))
	if up == nil {
		return
	}

	rows, total, err := fetchTokenPage(r.Context(), up, f, page, pageSize)
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}

	items := make([]TokenView, 0, len(rows))
	for _, t := range rows {
		items = append(items, TokenView{
			ID: t.ID, Name: t.Name, Key: t.Key, Status: t.Status, StatusName: tokenStatusName(t.Status),
			Username: t.Username, Group: t.Group,
			RemainQuota: t.RemainQuota, UsedQuota: t.UsedQuota, UnlimitedQuota: t.UnlimitedQuota,
			ExpiredTime: t.ExpiredTime, CreatedTime: t.CreatedTime, AccessedTime: t.AccessedTime,
			RPMLimit: t.RPMLimit, ModelLimitsEnabled: t.ModelLimitsEnabled, ModelLimits: t.ModelLimits,
			AllowIps: t.AllowIps, Remark: t.Remark, DeptName: t.DeptName,
		})
	}
	writeJSON(w, http.StatusOK, QueryResult{Items: items, Total: total, Page: page, PageSize: pageSize})
}

func parseTokenFilter(q url.Values) upstream.TokenFilter {
	f := upstream.TokenFilter{
		Keyword:  q.Get("keyword"),
		Token:    q.Get("token"),
		Username: q.Get("username"),
		Group:    q.Get("group"),
	}
	if s, _ := strconv.Atoi(q.Get("status")); s > 0 {
		f.Status = s
	}
	return f
}

func fetchTokenPage(ctx context.Context, up upstream.Upstream, f upstream.TokenFilter, page, pageSize int) ([]upstream.TokenRow, int64, error) {
	if tokenFilterEmpty(f) {
		return up.TokenList(ctx, page, pageSize)
	}
	return up.TokenSearch(ctx, f, page, pageSize)
}

// tokenFilterEmpty 判断是否无任何过滤条件（决定走 List 还是 Search）。
func tokenFilterEmpty(f upstream.TokenFilter) bool {
	return f.Keyword == "" && f.Token == "" && f.Username == "" && f.Group == "" && f.Status == 0
}

const maxExportPages = 10000

// Export GET /f/tokenaggr/api/export 导出当前筛选条件命中的全部令牌为 CSV。
func (h *Handler) Export(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	up := h.resolveUpstream(w, q.Get("station"))
	if up == nil {
		return
	}

	rows, err := fetchAllTokens(r.Context(), up, parseTokenFilter(q))
	if err != nil {
		if _, ok := err.(*upstream.UpstreamError); ok {
			writeUpstreamErr(w, err)
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{
			"error": err.Error(),
			"code":  "token_export_failed",
		})
		return
	}

	data, err := encodeTokenCSV(rows)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="tokenaggr_export.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func fetchAllTokens(ctx context.Context, up upstream.Upstream, f upstream.TokenFilter) ([]upstream.TokenRow, error) {
	all := make([]upstream.TokenRow, 0)
	var total int64
	for page := 1; page <= maxExportPages; page++ {
		rows, pageTotal, err := fetchTokenPage(ctx, up, f, page, maxPageSize)
		if err != nil {
			return nil, err
		}
		if pageTotal < 0 {
			return nil, fmt.Errorf("上游返回了无效的令牌总数")
		}
		if page == 1 {
			total = pageTotal
			if total > int64(maxExportPages*maxPageSize) {
				return nil, fmt.Errorf("令牌数量超过单次导出上限")
			}
		} else if pageTotal != total {
			return nil, fmt.Errorf("导出期间令牌总数发生变化")
		}

		if len(rows) == 0 {
			if int64(len(all)) == total {
				return all, nil
			}
			return nil, fmt.Errorf("上游返回了不完整的令牌分页")
		}
		all = append(all, rows...)
		if int64(len(all)) > total {
			return nil, fmt.Errorf("上游令牌分页数量超过总数")
		}
		if int64(len(all)) == total {
			return all, nil
		}
		if len(rows) < maxPageSize {
			return nil, fmt.Errorf("上游返回了不完整的令牌分页")
		}
	}
	return nil, fmt.Errorf("令牌数量超过单次导出页数上限")
}

var tokenCSVHeader = []string{
	"id", "name", "key", "status", "status_name", "username", "group", "remain_quota", "used_quota",
	"unlimited_quota", "expired_time", "created_time", "accessed_time", "rpm_limit", "model_limits_enabled",
	"model_limits", "allow_ips", "remark", "dept_name", "groups", "smart_route_enabled", "cross_group_retry",
	"channel_route_enabled", "channel_route_id", "dept_id",
}

func encodeTokenCSV(rows []upstream.TokenRow) ([]byte, error) {
	var buf bytes.Buffer
	_, _ = buf.Write([]byte{0xEF, 0xBB, 0xBF})
	writer := csv.NewWriter(&buf)
	if err := writer.Write(tokenCSVHeader); err != nil {
		return nil, err
	}
	for _, row := range rows {
		if err := writer.Write(tokenCSVRecord(row)); err != nil {
			return nil, err
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func tokenCSVRecord(t upstream.TokenRow) []string {
	return []string{
		strconv.FormatInt(t.ID, 10), t.Name, t.Key, strconv.Itoa(t.Status), tokenStatusName(t.Status), t.Username, t.Group,
		strconv.FormatInt(t.RemainQuota, 10), strconv.FormatInt(t.UsedQuota, 10), strconv.FormatBool(t.UnlimitedQuota),
		exportTime(t.ExpiredTime, true), exportTime(t.CreatedTime, false), exportTime(t.AccessedTime, false),
		strconv.FormatInt(t.RPMLimit, 10), strconv.FormatBool(t.ModelLimitsEnabled), t.ModelLimits, t.AllowIps, t.Remark,
		t.DeptName, t.Groups, strconv.FormatBool(t.SmartRouteEnabled), strconv.FormatBool(t.CrossGroupRetry),
		strconv.FormatBool(t.ChannelRouteEnabled), strconv.FormatInt(t.ChannelRouteID, 10), strconv.FormatInt(t.DeptID, 10),
	}
}

func exportTime(sec int64, expiry bool) string {
	if expiry && sec == -1 {
		return "永不过期"
	}
	if sec <= 0 {
		return "-"
	}
	return time.Unix(sec, 0).UTC().Format(time.RFC3339)
}

// Currency GET /f/tokenaggr/api/currency?station=xxx 代理主站计费展示配置。
func (h *Handler) Currency(w http.ResponseWriter, r *http.Request) {
	up := h.resolveUpstream(w, r.URL.Query().Get("station"))
	if up == nil {
		return
	}
	cfg, err := up.CurrencyConfig(r.Context())
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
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

// resolveUpstream 按 station 取上游客户端；无效时写 502 并返回 nil。
// 调用方必须在返回 nil 时立即 return，避免对 nil 上游解引用 panic。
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

// QuotaDelta POST /f/tokenaggr/api/quota-delta 管理员调整令牌额度（增加/扣减）。
// 交互单位是金额（人民币/美元等），内部换算成 quota 后走主站 PUT /api/token/all 覆写。
// 注意：read-modify-write 路径存在竞态（调整期间令牌若有消费会被覆写抹掉），
// 已收窄风险（读到写之间无额外网络往返）并在审计 detail 记录前后 quota 供事后对账。
func (h *Handler) QuotaDelta(w http.ResponseWriter, r *http.Request) {
	var req QuotaDeltaReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}

	// 1. 基础校验
	if req.DeltaAmount <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "delta_amount 必须大于 0"})
		return
	}
	if req.Direction != "increase" && req.Direction != "decrease" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "direction 必须为 increase 或 decrease"})
		return
	}

	station := r.URL.Query().Get("station")
	up := h.resolveUpstream(w, station)
	if up == nil {
		return
	}

	// 2. 拉取计费配置（换算金额→quota）
	cfg, err := up.CurrencyConfig(r.Context())
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	deltaQuota := cfg.DisplayToQuota(req.DeltaAmount)
	if req.Direction == "decrease" {
		deltaQuota = -deltaQuota
	}

	// 3. 读取令牌完整字段（避免覆写时打成零值）
	token, err := up.TokenGetByID(r.Context(), req.TokenID)
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}

	// 4. 业务校验
	if token.UnlimitedQuota {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无限额度令牌不可调整"})
		return
	}

	newQuota := token.RemainQuota + deltaQuota
	if newQuota < 0 {
		_, symbol, _ := cfg.DisplayScale()
		currentAmount := cfg.QuotaToDisplay(token.RemainQuota)
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error":          fmt.Sprintf("扣减后余额为负（当前余额：%s%.2f）", symbol, currentAmount),
			"current_quota":  fmt.Sprintf("%d", token.RemainQuota),
			"current_amount": fmt.Sprintf("%.2f", currentAmount),
		})
		return
	}

	// 上限校验：跟随主站 controller/token.go:635 的 1000000000 * QuotaPerUnit
	perUnit := cfg.QuotaPerUnit
	if perUnit <= 0 {
		perUnit = 500000 // defaultQuotaPerUnit
	}
	maxQuota := int64(1000000000 * perUnit)
	if newQuota > maxQuota {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": fmt.Sprintf("调整后额度超过上限（%d）", maxQuota),
		})
		return
	}

	// 5. 写主站（覆写路径，完整字段回填 + 仅改 remain_quota）
	if err := up.TokenUpdateQuota(r.Context(), token, newQuota); err != nil {
		writeUpstreamErr(w, err)
		return
	}

	// 6. 写审计 detail（含金额、前后余额、货币符号）
	_, symbol, _ := cfg.DisplayScale()
	if symbol == "" {
		symbol = "$" // 兜底
	}
	detailJSON := fmt.Sprintf(`{"token_id":%d,"token_name":%q,"username":%q,"delta_amount":%.2f,"currency":%q,"delta_quota":%d,"before_quota":%d,"after_quota":%d,"station":%q}`,
		token.ID, token.Name, token.Username, req.DeltaAmount, symbol, deltaQuota, token.RemainQuota, newQuota, station)
	if h.audit != nil {
		h.audit("tokenaggr", detailJSON, r)
	}

	// 7. 返回成功响应
	writeJSON(w, http.StatusOK, QuotaDeltaResp{
		TokenID:     token.ID,
		TokenName:   token.Name,
		BeforeQuota: token.RemainQuota,
		AfterQuota:  newQuota,
		DeltaQuota:  deltaQuota,
		Currency:    symbol,
	})
}
