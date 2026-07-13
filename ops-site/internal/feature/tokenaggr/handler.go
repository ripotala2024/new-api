package tokenaggr

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// Handler 持有按 station 取上游客户端的工厂。模块不持有 SK。
type Handler struct {
	upstream func(stationID string) upstream.Upstream
}

// New 构造 tokenaggr handler。
func New(up func(stationID string) upstream.Upstream) *Handler {
	return &Handler{upstream: up}
}

// Query GET /f/tokenaggr/api/query?station=cn&keyword=&token=&username=&group=&status=&p=&page_size=
// 无过滤走 TokenList，有过滤走 TokenSearch，代理主站官方 REST（key 已脱敏）。
func (h *Handler) Query(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := upstream.TokenFilter{
		Keyword:  q.Get("keyword"),
		Token:    q.Get("token"),
		Username: q.Get("username"),
		Group:    q.Get("group"),
	}
	if s, _ := strconv.Atoi(q.Get("status")); s > 0 {
		f.Status = s
	}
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

	var (
		rows  []upstream.TokenRow
		total int64
		err   error
	)
	if tokenFilterEmpty(f) {
		rows, total, err = up.TokenList(r.Context(), page, pageSize)
	} else {
		rows, total, err = up.TokenSearch(r.Context(), f, page, pageSize)
	}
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

// tokenFilterEmpty 判断是否无任何过滤条件（决定走 List 还是 Search）。
func tokenFilterEmpty(f upstream.TokenFilter) bool {
	return f.Keyword == "" && f.Token == "" && f.Username == "" && f.Group == "" && f.Status == 0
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
