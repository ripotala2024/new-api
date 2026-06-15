// Package server 组装 net/http mux，挂载 Feature + 静态资源 + 登录。
package server

import (
	"embed"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

//go:embed static/*
var staticFS embed.FS

// Options 是 Server 的构造参数。
type Options struct {
	Logger      *slog.Logger
	Auth        *auth.Manager
	AdminUser   string
	AdminPass   string
	Features    []string        // OPS_FEATURES：本实例开启的功能 id
	AllFeatures []shell.Feature // 所有可用功能（按 Features 过滤挂载）
	Deps        shell.Deps
}

// Server 持有装配好的 mux 与注册的 jobs。
type Server struct {
	opts    Options
	mux     *http.ServeMux
	handler http.Handler
	jobs    []jobs.Job
	nav     []navItem // 已挂载 feature 的导航项（按挂载顺序）
}

// navItem 是侧栏/首页导航的一项。
type navItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// muxRouter 把 *http.ServeMux 适配成 shell.Router，按 feature 前缀挂载。
type muxRouter struct {
	mux    *http.ServeMux
	prefix string // 如 "/f/channel"
}

// Handle 把 method+pattern 挂到 prefix 下（Go 1.22+ "METHOD /path" 模式）。
func (r muxRouter) Handle(method, pattern string, h http.HandlerFunc) {
	r.mux.HandleFunc(method+" "+r.prefix+pattern, h)
}

// New 构造 Server：挂 /login、/static/，按 Features 过滤挂载 Feature 到 /f/<id>/。
func New(opts Options) *Server {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	s := &Server{opts: opts, mux: http.NewServeMux()}

	// 公开路由：登录、静态资源。
	s.mux.HandleFunc("/login", opts.Auth.LoginHandler(opts.AdminUser, opts.AdminPass))
	s.mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.FS(mustStaticSub()))))
	// 受保护的共享端点：站点下拉列表（仅 {id,name}，不含 SK），各 feature UI 复用。
	s.mux.HandleFunc("GET /api/stations", s.stationsHandler)
	// 受保护的共享端点：已启用功能导航（{id,title}），首页/侧栏据此渲染。
	s.mux.HandleFunc("GET /api/features", s.featuresHandler)
	// 按开关过滤挂载 Feature。
	enabled := map[string]bool{}
	for _, id := range opts.Features {
		enabled[id] = true
	}
	for _, f := range opts.AllFeatures {
		if !enabled[f.ID()] {
			continue
		}
		f.Mount(muxRouter{mux: s.mux, prefix: "/f/" + f.ID()}, opts.Deps)
		s.jobs = append(s.jobs, f.Jobs()...)
		s.nav = append(s.nav, navItem{ID: f.ID(), Title: f.Title()})
	}
	// 首页：从已挂载 feature 自动生成导航。
	s.mux.HandleFunc("GET /{$}", s.homeHandler)

	s.handler = s.gate()
	return s
}

// gate 包一层中间件：/login 与 /static/ 放行，其余过 Auth.Require。
func (s *Server) gate() http.Handler {
	protected := s.opts.Auth.Require(s.mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" || strings.HasPrefix(r.URL.Path, "/static/") {
			s.mux.ServeHTTP(w, r)
			return
		}
		protected.ServeHTTP(w, r)
	})
}

// Handler 返回装配好的顶层 http.Handler。
func (s *Server) Handler() http.Handler { return s.handler }

// stationsHandler 返回站点下拉列表 {id,name}，绝不泄露 SK/base_url。
func (s *Server) stationsHandler(w http.ResponseWriter, _ *http.Request) {
	type stationView struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	out := []stationView{}
	if s.opts.Deps.Stations != nil {
		for _, st := range s.opts.Deps.Stations.All() {
			out = append(out, stationView{ID: st.ID, Name: st.Name})
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{"stations": out})
}

// featuresHandler 返回已启用功能导航 {id,title}。
func (s *Server) featuresHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{"features": s.nav})
}

// homeHandler 渲染首页：从已挂载 feature 自动生成导航卡片。
func (s *Server) homeHandler(w http.ResponseWriter, _ *http.Request) {
	var sb strings.Builder
	sb.WriteString(`<!DOCTYPE html><html lang="zh-CN"><head><meta charset="UTF-8">`)
	sb.WriteString(`<meta name="viewport" content="width=device-width,initial-scale=1.0">`)
	sb.WriteString(`<title>new-api 运维外壳</title><link rel="stylesheet" href="/static/shell.css">`)
	sb.WriteString(`<style>.nav-grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(200px,1fr));gap:14px;padding:24px;}`)
	sb.WriteString(`.nav-card{display:block;padding:20px;border:1px solid #e2e8f0;border-radius:12px;background:#fff;text-decoration:none;color:#1e293b;font-size:15px;font-weight:600;}`)
	sb.WriteString(`.nav-card:hover{border-color:#2563eb;box-shadow:0 2px 8px rgba(37,99,235,.1);}`)
	sb.WriteString(`.empty{padding:60px;text-align:center;color:#94a3b8;}</style></head><body>`)
	sb.WriteString(`<div class="main"><div class="page-header"><div class="page-title">运维外壳</div>`)
	sb.WriteString(`<div class="page-sub">多主站只读看板 + 受控操作</div></div>`)
	if len(s.nav) == 0 {
		sb.WriteString(`<div class="empty">未启用任何功能（设置 OPS_FEATURES）</div>`)
	} else {
		sb.WriteString(`<div class="nav-grid">`)
		for _, n := range s.nav {
			sb.WriteString(`<a class="nav-card" href="/f/` + n.ID + `/">` + htmlEscape(n.Title) + `</a>`)
		}
		sb.WriteString(`</div>`)
	}
	sb.WriteString(`</div></body></html>`)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(sb.String()))
}

// htmlEscape 转义导航标题，防注入。
func htmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}

// Jobs 返回所有已挂载 Feature 汇总的后台任务。
func (s *Server) Jobs() []jobs.Job { return s.jobs }

// mustStaticSub 返回 static/ 子文件系统（剥掉 embed 根下的 static 前缀）。
func mustStaticSub() fs.FS {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err)
	}
	return sub
}
