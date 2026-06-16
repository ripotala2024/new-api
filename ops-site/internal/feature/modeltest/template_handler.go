package modeltest

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
)

// templateHandler 持有模板 store，提供模板 CRUD。
// 铁律8：模板表只存模板体（name/category/prompt/...），绝无 url/sk/token。
// db 为 nil 时 List 降级为空数组、写操作返回 503。
type templateHandler struct{ store *TemplateStore }

func newTemplateHandler(db *sql.DB) *templateHandler {
	if db == nil {
		return &templateHandler{}
	}
	return &templateHandler{store: NewTemplateStore(db)}
}

// List GET /api/templates — 返回模板列表（无库时空数组降级）。
func (h *templateHandler) List(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		writeJSON(w, http.StatusOK, map[string]any{"templates": []Template{}})
		return
	}
	list, err := h.store.List(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"templates": list})
}

// Create POST /api/templates — 新增模板。
func (h *templateHandler) Create(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "本地库不可用"})
		return
	}
	var t Template
	if err := json.NewDecoder(r.Body).Decode(&t); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体解析失败"})
		return
	}
	id, err := h.store.Create(r.Context(), t)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id})
}

// Update PUT /api/templates — 更新模板。
func (h *templateHandler) Update(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "本地库不可用"})
		return
	}
	var t Template
	if err := json.NewDecoder(r.Body).Decode(&t); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体解析失败"})
		return
	}
	if err := h.store.Update(r.Context(), t); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// Delete DELETE /api/templates?id= — 删除模板。
func (h *templateHandler) Delete(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "本地库不可用"})
		return
	}
	id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if err := h.store.Delete(r.Context(), id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
