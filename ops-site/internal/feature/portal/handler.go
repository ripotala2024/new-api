package portal

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// handler 持有配置文件路径 + 内存站点列表，提供站点 CRUD。
// 所有写操作改内存切片后整体写回 portal.yaml（全量保存）。
// configPath 为空时降级为只读空列表（不写盘）。
type handler struct {
	configPath string
	mu         sync.Mutex
	sites      []SiteRow
}

func newHandler(configPath string, sites []SiteRow) *handler {
	if sites == nil {
		sites = []SiteRow{}
	}
	return &handler{configPath: configPath, sites: sites}
}

// List GET /api/sites — 返回站点列表（按 sort,id 排序）。
func (h *handler) List(w http.ResponseWriter, _ *http.Request) {
	h.mu.Lock()
	out := h.sorted()
	h.mu.Unlock()
	writeJSON(w, map[string]any{"sites": out})
}

// Create POST /api/sites — 新增站点（分配自增 id）。
func (h *handler) Create(w http.ResponseWriter, r *http.Request) {
	if h.configPath == "" {
		http.Error(w, "no store", http.StatusServiceUnavailable)
		return
	}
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
	h.mu.Lock()
	row.ID = h.nextID()
	h.sites = append(h.sites, row)
	err := savePortalConfig(h.configPath, h.sites)
	h.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"id": row.ID})
}

// Update PUT /api/sites — 按 id 更新站点。
func (h *handler) Update(w http.ResponseWriter, r *http.Request) {
	if h.configPath == "" {
		http.Error(w, "no store", http.StatusServiceUnavailable)
		return
	}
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
	h.mu.Lock()
	found := false
	for i := range h.sites {
		if h.sites[i].ID == row.ID {
			h.sites[i].Name, h.sites[i].URL = row.Name, row.URL
			h.sites[i].Icon, h.sites[i].Sort = row.Icon, row.Sort
			found = true
			break
		}
	}
	if !found {
		h.mu.Unlock()
		http.Error(w, "站点不存在", http.StatusNotFound)
		return
	}
	err := savePortalConfig(h.configPath, h.sites)
	h.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// Delete DELETE /api/sites?id= — 按 id 删除站点。
func (h *handler) Delete(w http.ResponseWriter, r *http.Request) {
	if h.configPath == "" {
		http.Error(w, "no store", http.StatusServiceUnavailable)
		return
	}
	id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	h.mu.Lock()
	kept := make([]SiteRow, 0, len(h.sites))
	for _, s := range h.sites {
		if s.ID != id {
			kept = append(kept, s)
		}
	}
	h.sites = kept
	err := savePortalConfig(h.configPath, h.sites)
	h.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// sorted 返回按 sort,id 升序的副本（调用方持锁）。
func (h *handler) sorted() []SiteRow {
	out := append([]SiteRow{}, h.sites...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Sort != out[j].Sort {
			return out[i].Sort < out[j].Sort
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// nextID 返回当前最大 id + 1（调用方持锁）。
func (h *handler) nextID() int64 {
	var max int64
	for _, s := range h.sites {
		if s.ID > max {
			max = s.ID
		}
	}
	return max + 1
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}
