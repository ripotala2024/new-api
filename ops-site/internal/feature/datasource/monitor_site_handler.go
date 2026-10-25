package datasource

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// maxMonitorSiteNameLen 限制监控站点名长度。Name 直接当移动端分段条标签用，
// 而段宽随段数等分缩小：390px 下 4 段每段 90px、5 段只剩 72px（实测），12px 字体
// 一行容得下 5 个汉字。CSS 侧已有省略号兜底（不会破版），这里的上限是为了让标签
// 在常见段数下**读得出来**——截成「一二三…」的分段条等于没有标签。
//
// 这不是数据完整性约束而是 UI 契约，故在入口拦住而非让用户到手机上才发现。
const maxMonitorSiteNameLen = 6

// normalizeMonitorSiteURL 校验监控站点 URL：必须是可解析的 http/https 绝对地址。
// 这里比关联系统严格（后者只 trim 不校验）——监控站点的 URL 要被 iframe 直接内嵌，
// 写错 scheme 的后果是手机上一片空白且无从排查，不如在保存时就拒掉。
func normalizeMonitorSiteURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", false
	}
	if u.Host == "" {
		return "", false
	}
	// 落库规范化形式而非原串：`http://10.0.0.1:8080/../admin` 这类路径原样入库后会被
	// frameSrc 拼进代理路径，虽然 net/http 发送前会再规范化一次（不会穿越到上游根以外），
	// 但库里存着未规范化的地址会让人误判寻址意图。
	return u.String(), true
}

// monitorSiteHandler 提供监控站点登记 CRUD。无凭据、明文存储，与 linkedHandler 同构。
type monitorSiteHandler struct {
	store *datasourcestore.Store
}

func newMonitorSiteHandler(store *datasourcestore.Store) *monitorSiteHandler {
	return &monitorSiteHandler{store: store}
}

// List GET /api/monitor-sites — 全量监控站点（含下线项），按 sort,id 排序。
func (h *monitorSiteHandler) List(w http.ResponseWriter, _ *http.Request) {
	out, err := h.store.ListMonitorSites()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sites": out})
}

// decodeMonitorSite 解析并校验请求体，失败时已写好响应（返回 ok=false）。
func decodeMonitorSite(w http.ResponseWriter, r *http.Request) (datasourcestore.MonitorSite, bool) {
	var row datasourcestore.MonitorSite
	if err := json.NewDecoder(r.Body).Decode(&row); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return row, false
	}
	row.Name = strings.TrimSpace(row.Name)
	if row.Name == "" {
		http.Error(w, "name 必填", http.StatusBadRequest)
		return row, false
	}
	if len([]rune(row.Name)) > maxMonitorSiteNameLen {
		http.Error(w, "name 过长：最多 "+strconv.Itoa(maxMonitorSiteNameLen)+" 个字（它要当移动端分段条标签）", http.StatusBadRequest)
		return row, false
	}
	u, ok := normalizeMonitorSiteURL(row.URL)
	if !ok {
		http.Error(w, "url 非法：需为完整的 http:// 或 https:// 地址", http.StatusBadRequest)
		return row, false
	}
	row.URL = u
	row.Note = strings.TrimSpace(row.Note)
	return row, true
}

// Create POST /api/monitor-sites — 新增监控站点。
func (h *monitorSiteHandler) Create(w http.ResponseWriter, r *http.Request) {
	row, ok := decodeMonitorSite(w, r)
	if !ok {
		return
	}
	id, err := h.store.CreateMonitorSite(row)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id})
}

// Update PUT /api/monitor-sites — 按 id 更新监控站点。
func (h *monitorSiteHandler) Update(w http.ResponseWriter, r *http.Request) {
	row, ok := decodeMonitorSite(w, r)
	if !ok {
		return
	}
	hit, err := h.store.UpdateMonitorSite(row)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !hit {
		http.Error(w, "监控站点不存在", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// Delete DELETE /api/monitor-sites?id= — 按 id 删除监控站点。
func (h *monitorSiteHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad site id", http.StatusBadRequest)
		return
	}
	if err := h.store.DeleteMonitorSite(id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
