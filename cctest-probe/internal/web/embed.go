// Package web 把前端构建产物嵌入二进制，实现单进程单容器部署。
package web

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// dist 是前端构建产物。all: 前缀确保以 _ 或 . 开头的文件也被嵌入
// （Vite 的产物目录里可能有这类文件）。
//
//go:embed all:dist
var dist embed.FS

// Handler 返回前端静态资源的 handler，带 SPA fallback。
//
// fallback 是必需的：前端用 react-router 做客户端路由，用户直接访问
// /detail/tier1/claude-opus-5-5 时服务端没有对应文件，必须回 index.html
// 让前端自己解析路径，否则刷新页面就是 404。
func Handler() http.Handler {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		// embed 的目录结构在编译期固定，运行时取不到说明构建有问题。
		panic("前端产物未正确嵌入: " + err.Error())
	}
	fileServer := http.FileServer(http.FS(sub))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" || name == "." {
			name = "index.html"
		}
		if _, err := fs.Stat(sub, name); err != nil {
			// 文件不存在 → 交给前端路由
			serveIndex(w, r, sub)
			return
		}
		fileServer.ServeHTTP(w, r)
	})
}

func serveIndex(w http.ResponseWriter, r *http.Request, sub fs.FS) {
	data, err := fs.ReadFile(sub, "index.html")
	if err != nil {
		http.Error(w, "前端未构建", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}
