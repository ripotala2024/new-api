package datasource

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// linkedHandler 持有 store，提供关联站点 CRUD。所有读写直接落 SQLite（明文，无凭据）。
type linkedHandler struct {
	store *datasourcestore.Store
}

func newLinkedHandler(store *datasourcestore.Store) *linkedHandler {
	return &linkedHandler{store: store}
}

// List GET /api/linked/sites — 返回关联站点列表（按 sort,id 排序）。
func (h *linkedHandler) List(w http.ResponseWriter, _ *http.Request) {
	out, err := h.store.ListLinked()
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
