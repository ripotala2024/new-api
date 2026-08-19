package shell

import (
	_ "embed"
	"net/http"
	"text/template"

	"github.com/QuantumNous/new-api/token-portal/internal/config"
)

//go:embed homepage.html
var homepageTpl string

// homepageData 是首页模板的渲染变量。
// BaseURL 来自 TP_STATIONS 第一个站；ConsoleURL 由 BaseURL 推导；
// DocsURL / PortalURL 来自 TP_BRAND_DOCS_URL / TP_BRAND_PORTAL_URL。
type homepageData struct {
	BaseURL    string
	ConsoleURL string
	DocsURL    string
	PortalURL  string
}

// handleHomepage 渲染 prd-index.html 首页，供 new-api 后台配置为「自定义首页来源」。
// 路由：GET /prd-index.html
//
// 该页面不含任何令牌、SK 或站点密钥，公开可访问。
// 多站点部署时使用第一个站点的 BaseURL（通常单站部署）。
func handleHomepage(cfg *config.Config) http.HandlerFunc {
	tpl := template.Must(template.New("homepage").Parse(homepageTpl))

	data := homepageData{
		BaseURL:   cfg.Stations[0].BaseURL,
		DocsURL:   cfg.Brand.DocsURL,
		PortalURL: cfg.Brand.PortalURL,
	}
	data.ConsoleURL = data.BaseURL + "/console"

	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		if err := tpl.Execute(w, data); err != nil {
			http.Error(w, "模板渲染失败: "+err.Error(), http.StatusInternalServerError)
		}
	}
}
