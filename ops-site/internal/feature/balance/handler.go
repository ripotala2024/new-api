package balance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Handler 余额监控前台 API（只读本地库 + target CRUD + 测试连接）。
type Handler struct {
	store   *Store
	queryFn queryFunc
	poll    *PollJob // 可选，Create/ImportCommit 成功后触发即时采集
}

// NewHandler 构造 handler。
func NewHandler(store *Store, queryFn queryFunc) *Handler {
	return &Handler{store: store, queryFn: queryFn}
}

// withPoll 注入 PollJob（feature.go 在构造后调用）。
func (h *Handler) withPoll(p *PollJob) { h.poll = p }

// TargetView 是列表行视图。
type TargetView struct {
	ID             int64    `json:"id"`
	Name           string   `json:"name"`
	BaseURLMasked  string   `json:"base_url_masked"`
	Threshold      float64  `json:"threshold"`
	Enabled        bool     `json:"enabled"`
	Balance        *float64 `json:"balance"`       // 最近成功余额；nil=无数据
	State          string   `json:"state"`         // ok/below/unknown
	TodayConsumed  float64  `json:"today_consumed"`
	Trend          []float64 `json:"trend"`        // 近 7 次成功余额
	LastChecked    int64    `json:"last_checked"`  // 最近采集秒级 unix
	UserID         int64    `json:"user_id"`
	ContactType    string   `json:"contact_type"`
	Contact        string   `json:"contact"`
	InvoiceType    string   `json:"invoice_type"`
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

// List GET /f/balance/api/targets
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	targets, err := h.store.ListAllTargets(ctx)
	if err != nil {
		writeBalErr(w, http.StatusInternalServerError, err)
		return
	}
	today := dayString(nowSec())
	views := make([]TargetView, 0, len(targets))
	for _, t := range targets {
		v := TargetView{
			ID: t.ID, Name: t.Name, BaseURLMasked: maskBaseURL(t.BaseURL),
			Threshold: t.Threshold, Enabled: t.Enabled, State: "unknown",
			UserID: t.UserID, ContactType: t.ContactType, Contact: t.Contact, InvoiceType: t.InvoiceType,
		}
		if last, ok, _ := h.store.LastSuccess(ctx, t.ID); ok {
			b := last.Balance
			v.Balance = &b
			v.State = StateOf(b, t.Threshold)
			v.LastChecked = last.CheckedAt
		}
		// 今日消耗：优先 balance_daily 当日行
		if rows, _ := h.store.DailySince(ctx, t.ID, today); len(rows) > 0 {
			v.TodayConsumed = rows[len(rows)-1].Consumed
		}
		// 近 7 次趋势
		if pts, _ := h.store.HistorySince(ctx, t.ID, 0); len(pts) > 0 {
			start := 0
			if len(pts) > 7 {
				start = len(pts) - 7
			}
			for _, p := range pts[start:] {
				v.Trend = append(v.Trend, p.Balance)
			}
		}
		views = append(views, v)
	}
	writeJSONBal(w, http.StatusOK, map[string]any{"targets": views})
}

type targetReq struct {
	Name        string  `json:"name"`
	BaseURL     string  `json:"base_url"`
	SK          string  `json:"sk"`
	Threshold   float64 `json:"threshold"`
	Enabled     bool    `json:"enabled"`
	UserID      int64   `json:"user_id"`
	ContactType string  `json:"contact_type"`
	Contact     string  `json:"contact"`
	InvoiceType string  `json:"invoice_type"`
}

// Create POST /f/balance/api/targets
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	var req targetReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeBalErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Name == "" || req.BaseURL == "" {
		writeJSONBal(w, http.StatusBadRequest, map[string]any{"error": "name 与 base_url 必填", "code": "invalid_param"})
		return
	}
	id, err := h.store.CreateTarget(r.Context(), Target{
		Name: req.Name, BaseURL: req.BaseURL, SK: req.SK, Threshold: req.Threshold, Enabled: req.Enabled,
		UserID: req.UserID, ContactType: req.ContactType, Contact: req.Contact, InvoiceType: req.InvoiceType,
	})
	if err != nil {
		writeBalErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSONBal(w, http.StatusOK, map[string]any{"id": id})
	// 立即采集一次，不必等 5min 轮询才看到余额。
	if h.poll != nil && req.Enabled {
		go h.poll.PollByID(context.Background(), id)
	}
}

// Update PUT /f/balance/api/targets/{id}
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeBalErr(w, http.StatusBadRequest, err)
		return
	}
	var req targetReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeBalErr(w, http.StatusBadRequest, err)
		return
	}
	cur, err := h.store.GetTarget(r.Context(), id)
	if err != nil {
		writeBalErr(w, http.StatusNotFound, err)
		return
	}
	cur.Name, cur.BaseURL, cur.Threshold, cur.Enabled = req.Name, req.BaseURL, req.Threshold, req.Enabled
	cur.UserID, cur.ContactType, cur.Contact, cur.InvoiceType = req.UserID, req.ContactType, req.Contact, req.InvoiceType
	if req.SK != "" { // 空 SK = 不改
		cur.SK = req.SK
	}
	if err := h.store.UpdateTarget(r.Context(), cur); err != nil {
		writeBalErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSONBal(w, http.StatusOK, map[string]any{"ok": true})
}

// Delete DELETE /f/balance/api/targets/{id}
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeBalErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.store.DeleteTarget(r.Context(), id); err != nil {
		writeBalErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSONBal(w, http.StatusOK, map[string]any{"ok": true})
}

// Trend GET /f/balance/api/targets/{id}/trend
func (h *Handler) Trend(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeBalErr(w, http.StatusBadRequest, err)
		return
	}
	ctx := r.Context()
	t, err := h.store.GetTarget(ctx, id)
	if err != nil {
		writeBalErr(w, http.StatusNotFound, err)
		return
	}
	daily, _ := h.store.DailySince(ctx, id, dayString(nowSec()-7*86400))
	hist, _ := h.store.HistorySince(ctx, id, nowSec()-7*86400)

	var curBal float64
	if last, ok, _ := h.store.LastSuccess(ctx, id); ok {
		curBal = last.Balance
	}
	// 日均消耗 = 近 7 日 balance_daily consumed 均值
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
	type point struct {
		TS      int64   `json:"ts"`
		Balance float64 `json:"balance"`
	}
	pts := make([]point, 0, len(hist))
	for _, p := range hist {
		pts = append(pts, point{TS: p.CheckedAt, Balance: p.Balance})
	}
	writeJSONBal(w, http.StatusOK, map[string]any{
		"name":           t.Name,
		"current_balance": curBal,
		"today_consumed":  todayConsumed,
		"avg_daily":       avgDaily,
		"days_left":       daysLeft,
		"daily":           daily,
		"history":         pts,
	})
}

// TestConn POST /f/balance/api/test-connection
func (h *Handler) TestConn(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID      int64  `json:"id"`
		BaseURL string `json:"base_url"`
		SK      string `json:"sk"`
		UserID  int64  `json:"user_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeBalErr(w, http.StatusBadRequest, err)
		return
	}
	// 空字段从库补全
	if req.ID > 0 && (req.BaseURL == "" || req.SK == "" || req.UserID == 0) {
		if t, err := h.store.GetTarget(r.Context(), req.ID); err == nil {
			if req.BaseURL == "" {
				req.BaseURL = t.BaseURL
			}
			if req.SK == "" {
				req.SK = t.SK
			}
			if req.UserID == 0 {
				req.UserID = t.UserID
			}
		}
	}
	bal, err := h.queryFn(r.Context(), req.BaseURL, req.SK, req.UserID)
	if err != nil {
		writeJSONBal(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSONBal(w, http.StatusOK, map[string]any{"ok": true, "balance": bal})
}

// maxUploadBytes 限制导入上传体积（10MB）。
const maxUploadBytes = 10 << 20

// ImportTemplate GET /f/balance/api/import/template?fmt=csv|xlsx 下载空模板。
func (h *Handler) ImportTemplate(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Query().Get("fmt") {
	case "xlsx":
		buf, err := importTemplateXLSX()
		if err != nil {
			writeBalErr(w, http.StatusInternalServerError, err)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		w.Header().Set("Content-Disposition", `attachment; filename="balance_import_template.xlsx"`)
		_, _ = w.Write(buf)
	default: // csv
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="balance_import_template.csv"`)
		_, _ = w.Write(importTemplateCSV())
	}
}

// parseUpload 从 multipart 表单解析上传文件，按后缀选 CSV/xlsx parser。
func (h *Handler) parseUpload(r *http.Request) ([]ImportRow, []string, error) {
	r.Body = http.MaxBytesReader(nil, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		return nil, nil, err
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	name := strings.ToLower(header.Filename)
	if strings.HasSuffix(name, ".xlsx") {
		rows, errs := parseImportXLSX(file)
		return rows, errs, nil
	}
	rows, errs := parseImportCSV(file)
	return rows, errs, nil
}

// importRowView 是预览/确认回显的单行（SK 已打码，绝不含明文）。
type importRowView struct {
	Name      string  `json:"name"`
	BaseURL   string  `json:"base_url"`
	SKMasked  string  `json:"sk_masked"`
	Threshold float64 `json:"threshold"`
	Enabled   bool    `json:"enabled"`
	Action    string  `json:"action"` // insert | update
}

func (h *Handler) existingNames(ctx context.Context) (map[string]bool, error) {
	targets, err := h.store.ListAllTargets(ctx)
	if err != nil {
		return nil, err
	}
	set := make(map[string]bool, len(targets))
	for _, t := range targets {
		set[t.Name] = true
	}
	return set, nil
}

// ImportPreview POST /f/balance/api/import/preview 解析上传 → 统计 + 打码回显。
func (h *Handler) ImportPreview(w http.ResponseWriter, r *http.Request) {
	rows, parseErrs, err := h.parseUpload(r)
	if err != nil {
		writeBalErr(w, http.StatusBadRequest, err)
		return
	}
	existing, err := h.existingNames(r.Context())
	if err != nil {
		writeBalErr(w, http.StatusInternalServerError, err)
		return
	}
	pre := diffPreview(rows, existing)
	pre.Errors = append(pre.Errors, parseErrs...)
	views := make([]importRowView, 0, len(rows))
	for _, row := range rows {
		action := "insert"
		if existing[row.Name] {
			action = "update"
		}
		views = append(views, importRowView{
			Name: row.Name, BaseURL: row.BaseURL, SKMasked: maskSK(row.SK),
			Threshold: row.Threshold, Enabled: row.Enabled, Action: action,
		})
	}
	writeJSONBal(w, http.StatusOK, map[string]any{"preview": pre, "rows": views})
}

// ImportCommit POST /f/balance/api/import/commit 按 name upsert（逐行收集错误）。
func (h *Handler) ImportCommit(w http.ResponseWriter, r *http.Request) {
	rows, parseErrs, err := h.parseUpload(r)
	if err != nil {
		writeBalErr(w, http.StatusBadRequest, err)
		return
	}
	ctx := r.Context()
	targets, err := h.store.ListAllTargets(ctx)
	if err != nil {
		writeBalErr(w, http.StatusInternalServerError, err)
		return
	}
	nameToID := make(map[string]int64, len(targets))
	for _, t := range targets {
		nameToID[t.Name] = t.ID
	}
	var inserted, updated int
	var touchedIDs []int64
	errs := append([]string(nil), parseErrs...)
	for _, row := range rows {
		if id, ok := nameToID[row.Name]; ok {
			uerr := h.store.UpdateTarget(ctx, Target{
				ID: id, Name: row.Name, BaseURL: row.BaseURL, SK: row.SK,
				Threshold: row.Threshold, Enabled: row.Enabled,
				UserID: row.UserID, ContactType: row.ContactType, Contact: row.Contact, InvoiceType: row.InvoiceType,
			})
			if uerr != nil {
				errs = append(errs, "更新「"+row.Name+"」失败: "+uerr.Error())
				continue
			}
			updated++
			if row.Enabled {
				touchedIDs = append(touchedIDs, id)
			}
		} else {
			newID, cerr := h.store.CreateTarget(ctx, Target{
				Name: row.Name, BaseURL: row.BaseURL, SK: row.SK,
				Threshold: row.Threshold, Enabled: row.Enabled,
				UserID: row.UserID, ContactType: row.ContactType, Contact: row.Contact, InvoiceType: row.InvoiceType,
			})
			if cerr != nil {
				errs = append(errs, "新增「"+row.Name+"」失败: "+cerr.Error())
				continue
			}
			nameToID[row.Name] = newID
			inserted++
			if row.Enabled {
				touchedIDs = append(touchedIDs, newID)
			}
		}
	}
	writeJSONBal(w, http.StatusOK, map[string]any{
		"inserted": inserted, "updated": updated, "errors": errs,
	})
	// 对本次新增/更新的启用站点立即采集一次，不必等轮询周期。
	if h.poll != nil {
		for _, id := range touchedIDs {
			go h.poll.PollByID(context.Background(), id)
		}
	}
}

func pathID(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PathValue("id"), 10, 64)
}

func writeJSONBal(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeBalErr(w http.ResponseWriter, code int, err error) {
	writeJSONBal(w, code, map[string]any{"error": err.Error(), "code": "balance_error"})
}
