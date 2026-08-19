// Package shell 组装 token-portal 顶层 HTTP 路由。
//
// shell 持有 SPA 静态资源与门户级接口（如 /api/services），
// 业务查询 API 仍由 viewer 注册。iframe 扩展服务只暴露菜单元数据，
// 不代理 HTML、不传令牌。
package shell

import (
	"log/slog"
	"net/http"

	"github.com/QuantumNous/new-api/token-portal/internal/config"
	"github.com/QuantumNous/new-api/token-portal/internal/feature/viewer"
)

// New 组装顶层 Handler：viewer API + 门户 services + SPA + API 404。
func New(cfg *config.Config, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()

	v := viewer.New(cfg.Stations, logger)
	v.Register(mux)

	services := cfg.Services
	if services == nil {
		services = []config.Service{}
	}
	mux.HandleFunc("GET /api/services", handleServices(services))
	mux.HandleFunc("GET /api/brand", handleBrand(cfg.Brand))
	mux.HandleFunc("GET /prd-index.html", handleHomepage(cfg))

	// SPA 兜底：非 /api/ 的 GET 一律回 index.html，前端自行切视图。
	// ServeMux 按路径具体度优先，上面的 API 路由不会被它截走。
	mux.HandleFunc("GET /", serveSPA)

	// 未注册的 /api/ 路径回 404，不被 SPA 兜底成 HTML —— 否则接口拼错时
	// 前端拿到一坨 HTML 再解析失败，错误信息毫无指向。
	//
	// 两条都必须限定方法：一条带方法、另一条不带（如 "/api/"）会被 ServeMux
	// 判为无法排序的冲突而 panic（前者方法更窄、后者路径更具体）。
	notFound := func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}
	mux.HandleFunc("GET /api/", notFound)
	mux.HandleFunc("POST /api/", notFound)

	return mux
}
