package server

import (
	"net/http"
	"strings"
)

// StripBasePath 把 ${basePath} 与 ${basePath}/... 改写成 /... 后再交给下游 handler。
//
// 用途：同域反代场景下，前端 assetPrefix=${basePath}（默认 /ops），HTML 中的资源/接口
// 路径都会带前缀。线上由 nginx 剥前缀后转给后端，后端只识别根路径；本地 dev 直连
// 3002 没有 nginx，必须由后端自己剥一次，否则 /ops/static/* 落到 NoRoute 兜回
// index.html，浏览器把 HTML 当 JS 解析报 SyntaxError。
//
// 行为：
//   - basePath 为空 / "/"：直接返回原 handler，no-op；
//   - 请求 path 等于 basePath 或以 basePath+"/" 开头：剥掉前缀（根 → "/"）；
//   - 其他 path（已被 nginx 剥过 / 内部健康检查 /health）：原样透传。
//
// 因此同一份代码在「nginx 已剥前缀」与「直连未剥」两种部署形态下都正确。
func StripBasePath(h http.Handler, basePath string) http.Handler {
	basePath = strings.TrimRight(basePath, "/")
	if basePath == "" {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case p == basePath:
			rewrite(h, w, r, "/")
		case strings.HasPrefix(p, basePath+"/"):
			rewrite(h, w, r, strings.TrimPrefix(p, basePath))
		default:
			h.ServeHTTP(w, r)
		}
	})
}

func rewrite(h http.Handler, w http.ResponseWriter, r *http.Request, newPath string) {
	r2 := r.Clone(r.Context())
	u := *r.URL
	u.Path = newPath
	u.RawPath = ""
	r2.URL = &u
	h.ServeHTTP(w, r2)
}
