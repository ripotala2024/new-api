package datasource

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// errStationNotFound 表示按 id 未找到运营站点记录。
var errStationNotFound = errors.New("站点不存在")

// operateHandler 聚合运营站点存储、registry 快照与上游探活所需的 HTTP 客户端。
type operateHandler struct {
	store *datasourcestore.Store
	reg   *station.Registry
	http  *http.Client
}

func newOperateHandler(store *datasourcestore.Store, reg *station.Registry, httpClient *http.Client) *operateHandler {
	return &operateHandler{store: store, reg: reg, http: httpClient}
}

// upsertRequest 是 POST /api/operate/stations 请求体。
type upsertRequest struct {
	ID               string  `json:"id"`
	Name             string  `json:"name"`
	BaseURL          string  `json:"base_url"`
	UID              int     `json:"uid"`
	SK               string  `json:"sk"`
	IsDefault        bool    `json:"is_default"`
	IsMain           bool    `json:"is_main"`
	LatmonEnabled    *bool   `json:"latmon_enabled"`
	ErrmonEnabled    *bool   `json:"errmon_enabled"`
	AnalyticsURL     *string `json:"analytics_url"`
	AnalyticsSK      string  `json:"analytics_sk"`
	ClearAnalyticsSK bool    `json:"clear_analytics_sk"`
	Sort             int     `json:"sort"`
}

// stationView 是列表响应；永远不含明文 SK 或分析站 SK。
type stationView struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	BaseURL           string `json:"base_url"`
	UID               int    `json:"uid"`
	SKMasked          string `json:"sk_masked"`
	IsDefault         bool   `json:"is_default"`
	IsMain            bool   `json:"is_main"`
	LatmonEnabled     bool   `json:"latmon_enabled"`
	ErrmonEnabled     bool   `json:"errmon_enabled"`
	AnalyticsURL      string `json:"analytics_url"`
	AnalyticsSKMasked string `json:"analytics_sk_masked"`
	HasAnalyticsSK    bool   `json:"has_analytics_sk"`
	Sort              int    `json:"sort"`
}

// testRequest 支持未保存表单即席测试；SK 为空且 ID 非空时取库中原令牌。
type testRequest struct {
	ID      string `json:"id"`
	BaseURL string `json:"base_url"`
	UID     int    `json:"uid"`
	SK      string `json:"sk"`
}

// List 返回全部运营站点视图；SK 只以脱敏形式出现。
func (h *operateHandler) List(w http.ResponseWriter, r *http.Request) {
	recs, err := h.store.ListOperate()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	views := make([]stationView, 0, len(recs))
	for _, rec := range recs {
		views = append(views, stationView{
			ID: rec.ID, Name: rec.Name, BaseURL: rec.BaseURL, UID: rec.UID,
			SKMasked: maskSK(rec.SK), IsDefault: rec.IsDefault, IsMain: rec.IsMain,
			LatmonEnabled: !rec.LatmonDisabled, ErrmonEnabled: !rec.ErrmonDisabled,
			AnalyticsURL: rec.AnalyticsURL, AnalyticsSKMasked: maskSecret(rec.AnalyticsSK),
			HasAnalyticsSK: rec.AnalyticsSK != "",
			Sort:           rec.Sort,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"stations": views})
}

// Upsert 新增或更新运营站点，成功后热重载 registry。
func (h *operateHandler) Upsert(w http.ResponseWriter, r *http.Request) {
	var req upsertRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid body"})
		return
	}
	req.ID, req.Name = strings.TrimSpace(req.ID), strings.TrimSpace(req.Name)
	req.BaseURL, req.SK = strings.TrimSpace(req.BaseURL), strings.TrimSpace(req.SK)
	req.AnalyticsSK = strings.TrimSpace(req.AnalyticsSK)
	if req.ID == "" || req.Name == "" || req.BaseURL == "" || req.UID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "id/name/base_url required and uid>0"})
		return
	}
	existing, exists, err := h.store.GetOperate(req.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if !exists && req.SK == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "sk required for new station"})
		return
	}
	// 请求未显式携带监控开关时：新增默认开启，编辑沿用原值，兼容旧调用方。
	latmonDisabled := existing.LatmonDisabled
	if req.LatmonEnabled != nil {
		latmonDisabled = !*req.LatmonEnabled
	}
	errmonDisabled := existing.ErrmonDisabled
	if req.ErrmonEnabled != nil {
		errmonDisabled = !*req.ErrmonEnabled
	}
	// 分析站 URL 指针语义：字段缺省时编辑沿用原值，显式空串清空，非空须为合法 HTTPS origin。
	analyticsURL := existing.AnalyticsURL
	if req.AnalyticsURL != nil {
		rawURL := strings.TrimRight(strings.TrimSpace(*req.AnalyticsURL), "/")
		if rawURL != "" {
			parsed, ok := station.NormalizeAnalyticsOrigin(rawURL)
			if !ok {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "分析站地址须为纯 HTTPS 根地址（如 https://analytics.example.com，不含路径或参数）"})
				return
			}
			analyticsURL = parsed.String()
		} else {
			analyticsURL = ""
		}
	}
	// 分析站 SK 非空时须满足分析站侧 ≥32 字节硬校验（analytics-site/internal/mirror/embed.go）。
	if !req.ClearAnalyticsSK && req.AnalyticsSK != "" && len(req.AnalyticsSK) < 32 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "分析站 SK 长度不能少于 32 字节（需与分析站 ANALYTICS_EMBED_SKEY_SECRET 一致）"})
		return
	}
	rec := datasourcestore.OperateRecord{
		ID: req.ID, Name: req.Name, BaseURL: req.BaseURL, UID: req.UID,
		SK: req.SK, IsDefault: req.IsDefault, IsMain: req.IsMain,
		LatmonDisabled: latmonDisabled, ErrmonDisabled: errmonDisabled,
		AnalyticsURL: analyticsURL, AnalyticsSK: req.AnalyticsSK, ClearAnalyticsSK: req.ClearAnalyticsSK,
		Sort: req.Sort,
	}
	if err := h.store.UpsertOperate(rec); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if err := h.reload(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// Delete 按 query id 删除运营站点，成功后热重载 registry。
func (h *operateHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "id required"})
		return
	}
	existed, err := h.store.DeleteOperate(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if !existed {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "站点不存在"})
		return
	}
	if err := h.reload(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// Test 对给定（或库中）凭据探活上游；失败仍回 200 便于 UI 展示错误分类。
func (h *operateHandler) Test(w http.ResponseWriter, r *http.Request) {
	var req testRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid body"})
		return
	}
	req.BaseURL, req.SK = strings.TrimSpace(req.BaseURL), strings.TrimSpace(req.SK)
	sk := req.SK
	if sk == "" && req.ID != "" {
		rec, ok, err := h.store.GetOperate(strings.TrimSpace(req.ID))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		if ok {
			sk = rec.SK
		}
	}
	if req.BaseURL == "" || req.UID <= 0 || sk == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "base_url/sk required and uid>0"})
		return
	}
	client := upstream.NewClient("probe", req.BaseURL, sk, req.UID, h.http)
	start := time.Now()
	_, err := client.ChannelList(r.Context())
	latency := time.Since(start).Milliseconds()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "latency_ms": latency, "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "latency_ms": latency, "message": "ok"})
}

// clientForStation 按 station id 取库中凭据构造上游客户端。
func (h *operateHandler) clientForStation(id string) (*upstream.Client, error, int) {
	rec, ok, err := h.store.GetOperate(strings.TrimSpace(id))
	if err != nil {
		return nil, err, http.StatusInternalServerError
	}
	if !ok {
		return nil, errStationNotFound, http.StatusNotFound
	}
	return upstream.NewClient(rec.ID, rec.BaseURL, rec.SK, rec.UID, h.http), nil, 0
}

// SqlExecStatus 读某站点主站的 SQL 执行能力当前配置（GET /api/operate/sql-exec?id=）。
// 失败仍回 200 并带 available=false + message，便于 UI 展示（权限不足/网络等分类）。
func (h *operateHandler) SqlExecStatus(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "id required"})
		return
	}
	client, err, code := h.clientForStation(id)
	if err != nil {
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	st, err := client.GetSqlExecStatus(r.Context())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"available": false, "message": err.Error()})
		return
	}
	notes, nerr := h.store.ListIPNotes(id)
	if nerr != nil {
		notes = map[string]string{} // 备注读失败降级为无备注，不阻断白名单展示
	}
	ips := splitWhitelistIPs(st.Whitelist)
	entries := make([]map[string]any, 0, len(ips))
	for _, ip := range ips {
		entries = append(entries, map[string]any{"ip": ip, "note": notes[ip]})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"available":       true,
		"enabled":         st.Enabled,
		"whitelist_empty": st.WhitelistEmpty,
		"whitelist":       st.Whitelist,
		"entries":         entries,
	})
}

// sqlExecToggleRequest 是 POST /api/operate/sql-exec 请求体。
type sqlExecToggleRequest struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

// SqlExecToggle 开/关某站点主站的 SQL 执行总开关（POST /api/operate/sql-exec）。
// 仅切换 SqlExecEnabled，不触碰 IP 白名单。切换后回读一次最新状态返回。
func (h *operateHandler) SqlExecToggle(w http.ResponseWriter, r *http.Request) {
	var req sqlExecToggleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid body"})
		return
	}
	if strings.TrimSpace(req.ID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "id required"})
		return
	}
	client, err, code := h.clientForStation(req.ID)
	if err != nil {
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	if err := client.SetSqlExecEnabled(r.Context(), req.Enabled); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	st, err := client.GetSqlExecStatus(r.Context())
	if err != nil {
		// 切换已成功，仅回读失败
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "enabled": req.Enabled, "message": "已切换（状态回读失败：" + err.Error() + "）"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"enabled":         st.Enabled,
		"whitelist_empty": st.WhitelistEmpty,
		"whitelist":       st.Whitelist,
	})
}

// wlEntry 是白名单一行：ip 为纯 IP/CIDR，note 可空。
type wlEntry struct {
	IP   string `json:"ip"`
	Note string `json:"note"`
}

// sqlExecWhitelistRequest 是 POST /api/operate/sql-exec/whitelist 请求体。
// 优先用 entries；entries 缺省时回退解析旧 whitelist 逗号串（兼容老前端缓存）。
type sqlExecWhitelistRequest struct {
	ID        string    `json:"id"`
	Entries   []wlEntry `json:"entries"`
	Whitelist string    `json:"whitelist"` // 回退：逗号分隔 CIDR/裸 IP
}

// SqlExecWhitelist 设置某站点主站的 SQL 执行全局 IP 白名单（POST /api/operate/sql-exec/whitelist）。
// 仅改 SqlExecGlobalAllowedIPs，不触碰总开关。设置后回读一次最新状态返回。
func (h *operateHandler) SqlExecWhitelist(w http.ResponseWriter, r *http.Request) {
	var req sqlExecWhitelistRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid body"})
		return
	}
	if strings.TrimSpace(req.ID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "id required"})
		return
	}
	var csv string
	var notes []datasourcestore.IPNote
	if len(req.Entries) > 0 {
		csv, notes = entriesToCSVAndNotes(req.Entries)
	} else {
		// 回退：老前端只传 whitelist 串，无备注
		csv = normalizeCSVList(req.Whitelist)
		for _, ip := range splitWhitelistIPs(csv) {
			notes = append(notes, datasourcestore.IPNote{IP: ip, Note: ""})
		}
	}
	client, err, code := h.clientForStation(req.ID)
	if err != nil {
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	if err := client.SetSqlExecWhitelist(r.Context(), csv); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	// 主站已落地，写本地备注失败仅告警不回滚（IP 是权威源，备注可后补）
	noteMsg := ""
	if nerr := h.store.ReplaceIPNotes(strings.TrimSpace(req.ID), notes); nerr != nil {
		noteMsg = "（备注保存失败：" + nerr.Error() + "）"
	}
	st, err := client.GetSqlExecStatus(r.Context())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "whitelist": csv, "message": "已保存（状态回读失败：" + err.Error() + "）" + noteMsg})
		return
	}
	stored, _ := h.store.ListIPNotes(strings.TrimSpace(req.ID))
	ips := splitWhitelistIPs(st.Whitelist)
	entries := make([]map[string]any, 0, len(ips))
	for _, ip := range ips {
		entries = append(entries, map[string]any{"ip": ip, "note": stored[ip]})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"enabled":         st.Enabled,
		"whitelist_empty": st.WhitelistEmpty,
		"whitelist":       st.Whitelist,
		"entries":         entries,
		"message":         "已保存" + noteMsg,
	})
}

// normalizeCSVList 按逗号切分、逐项 TrimSpace、丢弃空项后用 "," 重连。
func normalizeCSVList(s string) string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, ",")
}

// maskSK 脱敏令牌：保留尾 4 位，其余打码；长度不足 4 全部打码。
func maskSK(sk string) string {
	if len(sk) <= 4 {
		return "••••"
	}
	return "sk-••••••" + sk[len(sk)-4:]
}

// maskSecret 脱敏通用密钥（如分析站嵌入 SK）：空串返回空，否则保留尾 4 位。
func maskSecret(secret string) string {
	if secret == "" {
		return ""
	}
	if len(secret) <= 4 {
		return "••••"
	}
	return "••••••" + secret[len(secret)-4:]
}

// splitWhitelistIPs 把主站白名单串按逗号切分为有序、去重、非空的 IP/CIDR 列表。
func splitWhitelistIPs(csv string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, p := range strings.Split(csv, ",") {
		if p = strings.TrimSpace(p); p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// reload 从 store 读全量运营站点，转成 registry 快照并热重载（写操作成功后调用）。
func (h *operateHandler) reload() error {
	recs, err := h.store.ListOperate()
	if err != nil {
		return err
	}
	sts := make([]station.Station, 0, len(recs))
	defaultID := ""
	for _, r := range recs {
		sts = append(sts, station.Station{
			ID: r.ID, Name: r.Name, BaseURL: r.BaseURL, SK: r.SK, UID: r.UID,
			IsMain: r.IsMain, LatmonDisabled: r.LatmonDisabled, ErrmonDisabled: r.ErrmonDisabled,
			AnalyticsURL: r.AnalyticsURL, AnalyticsSK: r.AnalyticsSK,
		})
		if r.IsDefault {
			defaultID = r.ID
		}
	}
	h.reg.Reload(sts, defaultID)
	return nil
}

// writeJSON 以指定状态码序列化响应体。
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// entriesToCSVAndNotes 把白名单条目拆成推主站的纯 IP 串与存本地的备注列表。
// IP trim 后为空则整条丢弃；IP 去重（保留首次）；note 由 ReplaceIPNotes 决定空值不落库。
func entriesToCSVAndNotes(entries []wlEntry) (string, []datasourcestore.IPNote) {
	seen := map[string]bool{}
	ips := []string{}
	notes := []datasourcestore.IPNote{}
	for _, e := range entries {
		ip := strings.TrimSpace(e.IP)
		if ip == "" || seen[ip] {
			continue
		}
		seen[ip] = true
		ips = append(ips, ip)
		notes = append(notes, datasourcestore.IPNote{IP: ip, Note: strings.TrimSpace(e.Note)})
	}
	return strings.Join(ips, ","), notes
}
