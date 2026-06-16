package portal

import (
	"encoding/json"
	"net/http"
)

// sitesHandler GET /f/portal/api/sites — 返回配置的站点列表（无 SK）。
func (f *Feature) sitesHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{"sites": f.sites})
}
