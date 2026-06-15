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
	nav     []navItem // 已启用 feature 的导航项（保序）
}

// navItem 是侧栏导航项（暴露给 /api/nav）。
type navItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Path  string `json:"path"`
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
		s.nav = append(s.nav, navItem{ID: f.ID(), Title: f.Title(), Path: "/f/" + f.ID() + "/"})
	}

	// 外壳级 API 与首页重定向（受 gate 保护）。
	s.mux.HandleFunc("GET /api/nav", s.handleNav)
	s.mux.HandleFunc("GET /api/stations", s.handleStations)
	s.mux.HandleFunc("GET /{$}", s.handleRoot)

	s.handler = s.gate()
	return s
}

// handleNav 返回已启用 feature 的导航列表（保序）。
func (s *Server) handleNav(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, s.nav)
}

// handleStations 返回站点注册表（id+name），供各 feature 的站点切换器复用。
func (s *Server) handleStations(w http.ResponseWriter, _ *http.Request) {
	type st struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	out := []st{}
	if s.opts.Deps.Stations != nil {
		for _, x := range s.opts.Deps.Stations.All() {
			out = append(out, st{ID: x.ID, Name: x.Name})
		}
	}
	writeJSON(w, out)
}

// handleRoot 把 / 重定向到首个启用的 feature；无 feature 时返回提示页。
func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	if len(s.nav) > 0 {
		http.Redirect(w, r, s.nav[0].Path, http.StatusFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><p>未启用任何功能模块（OPS_FEATURES 为空）。</p>`))
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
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
