package viewer

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

// static 由前端构建产出（web/ 下 vite build 的 outDir 指向此处）。
// index.html 是 SPA 入口，assets/ 是带 hash 的 JS/CSS。
//
//go:embed all:static
var staticFS embed.FS

// assetsMaxAge 是带 hash 文件名的静态资源缓存时长。文件名变则 URL 变，
// 可以放心长缓存；index.html 另行处理，必须每次校验。
const assetsMaxAge = "public, max-age=31536000, immutable"

// serveSPA 托管前端产物：assets/ 下的文件按长缓存直接返回，
// 其余路径一律回 index.html，交给前端做视图切换。
func (v *Viewer) serveSPA(w http.ResponseWriter, r *http.Request) {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		http.Error(w, "static assets unavailable", http.StatusInternalServerError)
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/")
	if path != "" && path != "index.html" {
		if f, err := sub.Open(path); err == nil {
			_ = f.Close()
			if strings.HasPrefix(path, "assets/") {
				w.Header().Set("Cache-Control", assetsMaxAge)
			}
			http.FileServer(http.FS(sub)).ServeHTTP(w, r)
			return
		}
	}

	// index.html 不设长缓存：每次发版内容都变，但文件名不变。
	w.Header().Set("Cache-Control", "no-cache")
	index, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		http.Error(w, "index.html not found — 需先执行前端构建", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(index)
}
