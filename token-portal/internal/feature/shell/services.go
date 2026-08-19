package shell

import (
	"encoding/json"
	"net/http"

	"github.com/QuantumNous/new-api/token-portal/internal/config"
)

// handleServices 返回门户扩展服务菜单（id/title/url/icon）。
// 只序列化配置里的公开元数据，不含站点 SK 或任何令牌。
func handleServices(services []config.Service) http.HandlerFunc {
	// 启动时固定快照，运行期配置不热更新。
	items := make([]map[string]string, 0, len(services))
	for _, s := range services {
		item := map[string]string{
			"id":    s.ID,
			"title": s.Title,
			"url":   s.URL,
		}
		if s.Icon != "" {
			item["icon"] = s.Icon
		} else {
			// 与前端约定：字段始终出现，空串表示无图标。
			item["icon"] = ""
		}
		items = append(items, item)
	}
	return func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
