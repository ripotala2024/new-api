// Package server 组装 net/http mux，挂载 Feature + 静态资源 + 登录。
package server

import (
	"embed"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"sort"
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

// navItem 是侧栏/首页导航的一项（暴露给 /api/nav 与 /api/features）。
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
	// 受保护的共享端点：站点下拉列表（仅 {id,name}，不含 SK），各 feature UI 复用。
	s.mux.HandleFunc("GET /api/stations", s.stationsHandler)
	// 受保护的共享端点：已启用功能导航。
	// /api/features 返回 {features:[{id,title,path}]}；/api/nav 返回裸数组，供 shell-nav.js 渲染侧栏。
	s.mux.HandleFunc("GET /api/features", s.featuresHandler)
	s.mux.HandleFunc("GET /api/nav", s.handleNav)
	// 退出登录：清会话 cookie 后跳登录页（带合法 cookie 才能到达，符合登录态退出语义）。
	s.mux.HandleFunc("POST /logout", s.handleLogout)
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
	// 首页：重定向到首个已启用 feature（无 feature 时返回提示页）。
	s.mux.HandleFunc("GET /{$}", s.handleRoot)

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

// stationsHandler 返回站点下拉列表 {stations:[{id,name}]}，绝不泄露 SK/base_url。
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
	writeJSON(w, map[string]any{"stations": out})
}

// featuresHandler 返回已启用功能导航 {features:[{id,title,path}]}。
func (s *Server) featuresHandler(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"features": s.nav})
}

// navGroup 是一组同分组的导航项，供 shell-nav.js 渲染分组侧栏。
type navGroup struct {
	Group string    `json:"group"`
	Order int       `json:"order"`
	Items []navItem `json:"items"`
}

// handleNav 把已启用 feature 按分组聚合后返回（分组按 order 升序，组内保挂载序）。
func (s *Server) handleNav(w http.ResponseWriter, _ *http.Request) {
	byGroup := map[string]*navGroup{}
	for _, it := range s.nav {
		g := groupOf(it.ID)
		grp, ok := byGroup[g]
		if !ok {
			grp = &navGroup{Group: g, Order: groupOrder(g)}
			byGroup[g] = grp
		}
		grp.Items = append(grp.Items, it)
	}
	out := make([]navGroup, 0, len(byGroup))
	for _, g := range byGroup {
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Order < out[j].Order })
	writeJSON(w, out)
}

// handleLogout 清除会话 cookie 并 302 跳 /login。
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: auth.CookieName, Value: "", Path: "/",
		MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, "/login", http.StatusFound)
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
