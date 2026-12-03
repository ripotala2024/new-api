package shell

import (
	"net/http"
	"net/url"
)

// AppPath 是 React SPA 外壳入口（见 server.go 的 /app/ 挂载）。
const AppPath = "/app/"

// RedirectToApp 把已迁移为原生 React 页面的旧地址重定向到 SPA 外壳的对应页面。
//
// 书签与钉钉告警链接（如 /f/errmon/detail?event=12）仍指向 Feature 前缀；请求先经过
// 外壳的登录与 RBAC 网关，再由这里转到 /app/#<path?query>。hash 按 encodeURIComponent
// 语义编码（PathEscape 会转义 / 与 ?），SPA 端 decodeURIComponent 后得到原路径与查询串。
// 直接写 Location 而不走 http.Redirect：后者会在第一个 ? 处切分并清理路径，
// 对含 # 的目标地址不安全。
func RedirectToApp(w http.ResponseWriter, r *http.Request) {
	target := r.URL.Path
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	w.Header().Set("Location", AppPath+"#"+url.PathEscape(target))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusFound)
}
