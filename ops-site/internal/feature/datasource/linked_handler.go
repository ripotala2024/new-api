package datasource

import (
	"encoding/json"
	"fmt"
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
	store   *datasourcestore.Store
	hasPerm func(r *http.Request, permID, requiredLevel string) bool
}

func newLinkedHandler(store *datasourcestore.Store) *linkedHandler {
	return &linkedHandler{store: store}
}

func (h *linkedHandler) withPerm(fn func(r *http.Request, permID, requiredLevel string) bool) {
	h.hasPerm = fn
}

func managePermForCategory(category string) string {
	if category == "ops" {
		return "datasource-ops"
	}
	return "datasource-linked"
}

func sitePermForCategory(category string, id int64) string {
	if category == "ops" {
		return fmt.Sprintf("ops-site:%d", id)
	}
	return fmt.Sprintf("linked-site:%d", id)
}

// List GET /api/linked/sites?category=linked|ops[&scope=manage] — 返回指定分类站点列表（缺省 linked，按 sort,id 排序）。
// scope=manage 用于数据源管理页，校验分类管理权限并返回全量站点；
// 默认门户访问视角会按当前用户的具体站点权限（linked-site:<id> / ops-site:<id>）过滤，防止越权泄露未授权站点。
func (h *linkedHandler) List(w http.ResponseWriter, r *http.Request) {
	category, ok := normalizeCategory(r.URL.Query().Get("category"))
	if !ok {
		http.Error(w, "category 非法：仅支持 linked 或 ops", http.StatusBadRequest)
		return
	}
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	if h.hasPerm != nil && scope == "manage" && !h.hasPerm(r, managePermForCategory(category), "read") {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	out, err := h.store.ListLinked(category)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if h.hasPerm != nil && scope != "manage" {
		filtered := make([]datasourcestore.LinkedSite, 0, len(out))
		for _, site := range out {
			if h.hasPerm(r, sitePermForCategory(category, site.ID), "read") {
				filtered = append(filtered, site)
			}
		}
		out = filtered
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
	if h.hasPerm != nil && !h.hasPerm(r, managePermForCategory(category), "write") {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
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
	if h.hasPerm != nil {
		orig, found, err := h.store.GetLinked(row.ID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if !found {
			http.Error(w, "站点不存在", http.StatusNotFound)
			return
		}
		origCat, _ := normalizeCategory(orig.Category)
		if !h.hasPerm(r, managePermForCategory(origCat), "write") || !h.hasPerm(r, managePermForCategory(category), "write") {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
	}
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
	if h.hasPerm != nil {
		orig, found, err := h.store.GetLinked(id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if found {
			origCat, _ := normalizeCategory(orig.Category)
			if !h.hasPerm(r, managePermForCategory(origCat), "write") {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
	}
	if err := h.store.DeleteLinked(id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
