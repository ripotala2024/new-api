package portal

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

// handler 持有 store，提供站点 CRUD。所有读写直接落 SQLite（明文，无凭据）。
type handler struct {
	store *portalStore
}

func newHandler(store *portalStore) *handler {
	return &handler{store: store}
}

// List GET /api/sites — 返回站点列表（按 sort,id 排序）。
func (h *handler) List(w http.ResponseWriter, _ *http.Request) {
	out, err := h.store.List()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"sites": out})
}

// Create POST /api/sites — 新增站点（分配自增 id）。
func (h *handler) Create(w http.ResponseWriter, r *http.Request) {
	var row SiteRow
	if err := json.NewDecoder(r.Body).Decode(&row); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	row.Name, row.URL = strings.TrimSpace(row.Name), strings.TrimSpace(row.URL)
	if row.Name == "" || row.URL == "" {
		http.Error(w, "name 与 url 必填", http.StatusBadRequest)
		return
	}
	id, err := h.store.Create(row)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"id": id})
}

// Update PUT /api/sites — 按 id 更新站点。
func (h *handler) Update(w http.ResponseWriter, r *http.Request) {
	var row SiteRow
	if err := json.NewDecoder(r.Body).Decode(&row); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	row.Name, row.URL = strings.TrimSpace(row.Name), strings.TrimSpace(row.URL)
	if row.Name == "" || row.URL == "" {
		http.Error(w, "name 与 url 必填", http.StatusBadRequest)
		return
	}
	ok, err := h.store.Update(row)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !ok {
		http.Error(w, "站点不存在", http.StatusNotFound)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// Delete DELETE /api/sites?id= — 按 id 删除站点。
func (h *handler) Delete(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if err := h.store.Delete(id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}
