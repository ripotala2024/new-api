package datasource

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// linkedRegions 是关联系统站点允许的地域白名单；空字符串亦合法（历史数据/未标注）。
var linkedRegions = map[string]bool{
	"北京":  true,
	"新加坡": true,
	"东京":  true,
	"弗吉尼亚": true,
}

// normalizeRegion 去空白并校验地域白名单；非法值返回 false。空值视为合法（不强制标注）。
func normalizeRegion(region string) (string, bool) {
	region = strings.TrimSpace(region)
	if region == "" {
		return "", true
	}
	return region, linkedRegions[region]
}

// linkedPurposes 是允许的用途标记白名单；空字符串亦合法（绝大多数站点无用途）。
var linkedPurposes = map[string]bool{
	datasourcestore.PurposeModelIntel:   true,
	datasourcestore.PurposeAvailability: true,
}

// normalizePurpose 去空白并校验用途白名单。空值合法（无用途）。
// 用途只对 category=="linked" 有意义——ops（运维系统）不参与移动端监控 tab 的寻址，
// 给它标用途是配置错误，故此处连带校验 category。
func normalizePurpose(purpose, category string) (string, bool) {
	purpose = strings.TrimSpace(purpose)
	if purpose == "" {
		return "", true
	}
	if category != "linked" {
		return "", false
	}
	return purpose, linkedPurposes[purpose]
}

// normalizeCategory 去空白并校验数据源分类；空值默认 "linked"（关联系统），
// 非法值返回 ok=false。合法值仅 "linked"（关联系统）与 "ops"（运维系统）。
func normalizeCategory(category string) (string, bool) {
	category = strings.TrimSpace(category)
	if category == "" {
		return "linked", true
	}
	if category == "linked" || category == "ops" {
		return category, true
	}
	return "", false
}

// linkedHandler 持有 store，提供关联站点 CRUD。所有读写直接落 SQLite（明文，无凭据）。
type linkedHandler struct {
	store *datasourcestore.Store
}

func newLinkedHandler(store *datasourcestore.Store) *linkedHandler {
	return &linkedHandler{store: store}
}

// List GET /api/linked/sites?category=linked|ops — 返回指定分类站点列表（缺省 linked，按 sort,id 排序）。
func (h *linkedHandler) List(w http.ResponseWriter, r *http.Request) {
	category, ok := normalizeCategory(r.URL.Query().Get("category"))
	if !ok {
		http.Error(w, "category 非法：仅支持 linked 或 ops", http.StatusBadRequest)
		return
	}
	out, err := h.store.ListLinked(category)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sites": out})
}

// Create POST /api/linked/sites — 新增关联站点（分配自增 id）。
func (h *linkedHandler) Create(w http.ResponseWriter, r *http.Request) {
	var row datasourcestore.LinkedSite
	if err := json.NewDecoder(r.Body).Decode(&row); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	row.Name, row.URL = strings.TrimSpace(row.Name), strings.TrimSpace(row.URL)
	if row.Name == "" || row.URL == "" {
		http.Error(w, "name 与 url 必填", http.StatusBadRequest)
		return
	}
	region, ok := normalizeRegion(row.Region)
	if !ok {
		http.Error(w, "region 非法：仅支持 北京/新加坡/东京/弗吉尼亚 或留空", http.StatusBadRequest)
		return
	}
	row.Region = region
	category, catOK := normalizeCategory(row.Category)
	if !catOK {
		http.Error(w, "category 非法：仅支持 linked 或 ops", http.StatusBadRequest)
		return
	}
	row.Category = category
	purpose, purOK := normalizePurpose(row.Purpose, row.Category)
	if !purOK {
		http.Error(w, "purpose 非法：仅支持 model_intel / availability 或留空，且仅 category=linked 可标注", http.StatusBadRequest)
		return
	}
	row.Purpose = purpose
	row.Icon = strings.TrimSpace(row.Icon)
	if row.Icon == "" {
		row.Icon = guessIcon(row.Name, row.URL)
	}
	id, err := h.store.CreateLinked(row)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id})
}

// Update PUT /api/linked/sites — 按 id 更新关联站点。
func (h *linkedHandler) Update(w http.ResponseWriter, r *http.Request) {
	var row datasourcestore.LinkedSite
	if err := json.NewDecoder(r.Body).Decode(&row); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	row.Name, row.URL = strings.TrimSpace(row.Name), strings.TrimSpace(row.URL)
	if row.Name == "" || row.URL == "" {
		http.Error(w, "name 与 url 必填", http.StatusBadRequest)
		return
	}
	region, valid := normalizeRegion(row.Region)
	if !valid {
		http.Error(w, "region 非法：仅支持 北京/新加坡/东京/弗吉尼亚 或留空", http.StatusBadRequest)
		return
	}
	row.Region = region
	category, catOK := normalizeCategory(row.Category)
	if !catOK {
		http.Error(w, "category 非法：仅支持 linked 或 ops", http.StatusBadRequest)
		return
	}
	row.Category = category
	purpose, purOK := normalizePurpose(row.Purpose, row.Category)
	if !purOK {
		http.Error(w, "purpose 非法：仅支持 model_intel / availability 或留空，且仅 category=linked 可标注", http.StatusBadRequest)
		return
	}
	row.Purpose = purpose
	row.Icon = strings.TrimSpace(row.Icon)
	if row.Icon == "" {
		row.Icon = guessIcon(row.Name, row.URL)
	}
	ok, err := h.store.UpdateLinked(row)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !ok {
		http.Error(w, "站点不存在", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// Delete DELETE /api/linked/sites — 按 id 删除关联站点。
func (h *linkedHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if err := h.store.DeleteLinked(id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
