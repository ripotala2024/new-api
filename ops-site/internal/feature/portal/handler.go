package portal

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
)

// handler 持有 store，提供站点 CRUD。db 为 nil 时降级为只读空列表。
type handler struct{ store *Store }

func newHandler(db *sql.DB) *handler {
	if db == nil {
		return &handler{}
	}
	return &handler{store: NewStore(db)}
}

// List GET /api/sites — 返回站点列表（无库时空数组降级）。
func (h *handler) List(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		writeJSON(w, map[string]any{"sites": []SiteRow{}})
		return
	}
	list, err := h.store.List(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"sites": list})
}

// Create POST /api/sites — 新增站点。
func (h *handler) Create(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		http.Error(w, "no store", http.StatusServiceUnavailable)
		return
	}
	var row SiteRow
	if err := json.NewDecoder(r.Body).Decode(&row); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	id, err := h.store.Create(r.Context(), row)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"id": id})
}

// Update PUT /api/sites — 更新站点。
func (h *handler) Update(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		http.Error(w, "no store", http.StatusServiceUnavailable)
		return
	}
	var row SiteRow
	if err := json.NewDecoder(r.Body).Decode(&row); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if err := h.store.Update(r.Context(), row); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// Delete DELETE /api/sites?id= — 删除站点。
func (h *handler) Delete(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		http.Error(w, "no store", http.StatusServiceUnavailable)
		return
	}
	id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if err := h.store.Delete(r.Context(), id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}
