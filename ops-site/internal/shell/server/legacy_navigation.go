package server

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
)

// legacyNavigationTarget 只接管旧页面的顶层浏览器导航。
// /f 是 Feature API 的共同前缀，而非纯前端路由：不能把整个前缀无条件重定向。
func legacyNavigationTarget(r *http.Request) (string, bool) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return "", false
	}
	p := r.URL.Path
	if p == "/f" || p == "/f/" {
		return shell.AppPath, true
	}
	if !strings.HasPrefix(p, "/f/") {
		return "", false
	}

	parts := strings.SplitN(strings.TrimPrefix(p, "/f/"), "/", 3)
	if len(parts) > 1 {
		switch parts[1] {
		case "api", "proxy", "monitor-proxy":
			return "", false
		case "login":
			if parts[0] == "datasource" {
				// 关联站点代登录流程仍依赖独立页面。
				return "", false
			}
		}
	}

	path := strings.TrimRight(p, "/")
	dest := r.Header.Get("Sec-Fetch-Dest")
	// 关联系统、运维系统仍由 SPA 的 iframe 承载。缺少 Fetch Metadata
	// 的旧浏览器也要保留其承载页，避免 iframe 重定向后嵌套 SPA 或循环。
	if (path == "/f/datasource/view" || path == "/f/datasource/ops-view") && dest != "document" {
		return "", false
	}
	if dest != "document" && !(dest == "" && strings.Contains(r.Header.Get("Accept"), "text/html")) {
		return "", false
	}

	query := r.URL.RawQuery
	switch path {
	case "/f/alert", "/f/benchmark", "/f/billingalert", "/f/channel",
		"/f/datasource", "/f/errmon", "/f/latmon", "/f/logsync",
		"/f/modeltest", "/f/sqltpl", "/f/userbalance":
		path += "/"
	case "/f/datasource/operate", "/f/datasource/upstream", "/f/datasource/linked",
		"/f/datasource/ops-linked", "/f/datasource/monitor-sites", "/f/datasource/monitor",
		"/f/datasource/view", "/f/datasource/ops-view", "/f/errmon/detail", "/f/mhome/monitor":
		// 新外壳已有同名路由；保留查询参数。
	case "/f/logaggr":
		// 日志归集的独立页面已下线，改由分析站的日志查询接管。
		path = "/analytics/embed"
		values := r.URL.Query()
		values.Set("page", "logs")
		query = values.Encode()
	default:
		// 移动端旧首页、已下线页面和未知旧地址进入新版默认工作区。
		// SPA 根据当前用户的可访问菜单决定首页，不重新启用旧功能。
		return shell.AppPath, true
	}

	if query != "" {
		path += "?" + query
	}
	return shell.AppPath + "#" + url.PathEscape(path), true
}
