// Package server 组装 net/http mux，挂载 Feature + 静态资源 + 登录。
package server

import (
	"embed"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/authz"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/dingtalk"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

//go:embed static/*
var staticFS embed.FS

// Options 是 Server 的构造参数。
type Options struct {
	Logger        *slog.Logger
	Auth          *auth.Manager
	AdminUser     string
	AdminPass     string
	AllFeatures   []shell.Feature // 所有可用功能（按 Features 过滤挂载）
	Deps          shell.Deps
	Authz         *authz.Store // 可选：RBAC 授权存储；nil 时保持旧行为
	AllFeatureIDs []string     // 所有 feature ID，供 admin 角色矩阵使用
	DingTalk      *dingtalk.Authenticator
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
// Level 为当前用户对该 feature 的权限级别（read/write）；供前端禁用写按钮。
// 超管与无 Authz（旧行为）时固定 write；普通用户取 PermLevel 结果。
type navItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Path  string `json:"path"`
	Level string `json:"level"`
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
	verify := func(u, p string) (string, bool) {
		if opts.Authz == nil {
			return "", false
		}
		if usr, ok := opts.Authz.VerifyLogin(u, p); ok {
			return usr.Username, true
		}
		return "", false
	}
	s.mux.HandleFunc("/login", opts.Auth.LoginHandler(opts.AdminUser, opts.AdminPass, verify))
	s.mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.FS(mustStaticSub()))))
	// 钉钉小程序登录使用一次性 authCode 换取本地 Bearer Session。
	s.mux.HandleFunc("POST /api/dingtalk/miniapp/login", s.handleDingTalkMiniAppLogin)
	s.mux.HandleFunc("GET /api/dingtalk/miniapp/bootstrap", s.handleDingTalkMiniAppBootstrap)
	s.mux.HandleFunc("GET /api/dingtalk/miniapp/web-session", s.handleDingTalkMiniAppWebSession)
	s.mux.HandleFunc("GET /api/dingtalk/miniapp/web-login", s.handleDingTalkMiniAppWebLogin)
	// React SPA 入口：外壳自身受认证保护，静态资源继续由 /static/ 提供。
	s.mux.HandleFunc("GET /app", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/app/", http.StatusPermanentRedirect)
	})
	s.mux.Handle("/app/", http.StripPrefix("/app/", http.FileServer(http.FS(mustAppSub()))))
	// 受保护的共享端点：站点下拉列表（仅 {id,name}，不含 SK），各 feature UI 复用。
	s.mux.HandleFunc("GET /api/stations", s.stationsHandler)
	// 受保护的共享端点：已启用功能导航。
	// /api/features 返回 {features:[{id,title,path}]}；/api/nav 返回裸数组，供 shell-nav.js 渲染侧栏。
	s.mux.HandleFunc("GET /api/features", s.featuresHandler)
	s.mux.HandleFunc("GET /api/nav", s.handleNav)
 s.mux.HandleFunc("GET /analytics/embed",s.analyticsEmbed)
	// 外壳会话保活：有效会话临近过期时滚动续期，失效时返回 401 供顶层处理。
	s.mux.HandleFunc("GET /api/session/keepalive", s.handleSessionKeepalive)
	// 退出登录：清会话 cookie 后跳登录页（带合法 cookie 才能到达，符合登录态退出语义）。
	s.mux.HandleFunc("POST /logout", s.handleLogout)
	for _, f := range opts.AllFeatures {
		f.Mount(muxRouter{mux: s.mux, prefix: "/f/" + f.ID()}, opts.Deps)
		// 可选扩展：需要根路径路由的功能（如 datasource 反代 Next.js 的 /_next/ 资源）。
		if rm, ok := f.(shell.RootMounter); ok {
			rm.MountRoot(muxRouter{mux: s.mux, prefix: ""}, opts.Deps)
		}
		s.jobs = append(s.jobs, f.Jobs()...)
		// navExcluded 的 feature 路由已挂、鉴权照走，只是不进导航列表（见 group.go）。
		if navExcluded(f.ID()) {
			continue
		}
		s.nav = append(s.nav, navItem{ID: f.ID(), Title: f.Title(), Path: "/f/" + f.ID() + "/"})
	}
	// 首页进入持久化 SPA 外壳，旧 Feature 页面由 SPA 的 iframe 兼容承载。
	s.mux.HandleFunc("GET /{$}", s.handleRoot)

	// 管理控制台：仅当 Authz 启用时挂载，每个 handler 首行自校验超管。
	if opts.Authz != nil {
		s.mountAdmin()
	}

	s.handler = s.gate()
	return s
}

// gate 包一层中间件：/login 与 /static/ 放行，其余过 Auth.Require + authzGate。
func (s *Server) gate() http.Handler {
	protected := s.opts.Auth.Require(http.HandlerFunc(s.authzGate))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" || strings.HasPrefix(r.URL.Path, "/static/") ||
			r.URL.Path == "/api/dingtalk/miniapp/login" || r.URL.Path == "/api/dingtalk/miniapp/web-login" ||
			r.URL.Path == "/api/session/keepalive" {
			s.mux.ServeHTTP(w, r)
			return
		}
		// Bearer Session 供钉钉小程序直接访问现有 feature API，并继续经过同一套 RBAC。
		if s.dingTalkUser(r) != "" {
			s.authzGate(w, r)
			return
		}
		protected.ServeHTTP(w, r)
	})
}

// authzGate 在登录已通过后执行 RBAC 鉴权与审计写入。
// Authz==nil 时退化为直接转发（旧行为）。
func (s *Server) authzGate(w http.ResponseWriter, r *http.Request) {
	// Authz 未装配：直接放行（向后兼容旧测试与最小部署）。
	if s.opts.Authz == nil {
		s.mux.ServeHTTP(w, r)
		return
	}

	user := s.currentUser(r)
	isAdmin := user == s.opts.AdminUser
	isWrite := authz.IsWriteMethod(r.Method)
	// fail-closed：用小写路径做前缀判断，防止大小写绕过（/F/... 也视为 feature 路径）。
	// FeatureIDFromPath 仍用原始 path，因为 feature id 本身大小写敏感。
	isFeature := strings.HasPrefix(strings.ToLower(r.URL.Path), "/f/")

	// /admin 前缀直接转发，Task 6 自行校验超管。
	if strings.HasPrefix(r.URL.Path, "/admin") {
		s.mux.ServeHTTP(w, r)
		return
	}

	if isAdmin {
		// 超管：放行，但写请求需审计。
		if isWrite && isFeature {
			featureID, _ := authz.FeatureIDFromPath(r.URL.Path)
			s.serveWithAudit(w, r, user, featureID)
			return
		}
		s.mux.ServeHTTP(w, r)
		return
	}

	// 非 /f/ 路径（如 /api/nav、/api/features 等）：放行。
	if !isFeature {
		s.mux.ServeHTTP(w, r)
		return
	}

	// /f/ 路径：检查权限。
	featureID, ok := authz.FeatureIDFromPath(r.URL.Path)
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	// 鉴权豁免项（见 group.go 的 authzExemptIDs）：无权限行也放行读请求。
	// 写请求不豁免——豁免名单的前提就是该 feature 没有写接口，若将来加了写接口，
	// 它会落到下面的 PermLevel 校验上而非被静默放行。
	if authzExempt(featureID) && !isWrite {
		s.mux.ServeHTTP(w, r)
		return
	}
	level, userOK := s.opts.Authz.PermLevel(user, featureID)
	if !userOK {
		// 用户不存在或已禁用：重定向登录。
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	if !authz.Allow(level, r.Method) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	// 放行，写请求审计。
	if isWrite {
		s.serveWithAudit(w, r, user, featureID)
		return
	}
	s.mux.ServeHTTP(w, r)
}

// serveWithAudit 转发写请求并保证审计一定落库，即便下游 handler panic。
// 用 defer：handler panic 时先记审计（状态码取 handler 已写值，未写则按 500），
// 再重新抛出 panic 交由标准库返回 500，不改变对客户端的既有错误语义。
func (s *Server) serveWithAudit(w http.ResponseWriter, r *http.Request, user, featureID string) {
	rec := &statusRecorder{ResponseWriter: w}
	defer func() {
		p := recover()
		code := rec.statusCode()
		if p != nil && rec.code == 0 {
			// handler 在写任何响应头前 panic：标准库将返回 500。
			code = http.StatusInternalServerError
		}
		_ = s.opts.Authz.WriteAudit(authz.AuditEntry{
			TS:         time.Now().Unix(),
			Username:   user,
			FeatureID:  featureID,
			Method:     r.Method,
			Path:       r.URL.Path,
			Station:    r.URL.Query().Get("station"),
			StatusCode: code,
		})
		if p != nil {
			panic(p) // 保持原有 panic 传播，标准库 conn.serve 会 recover 并回 500。
		}
	}()
	s.mux.ServeHTTP(rec, r)
}

// currentUser 从 cookie 解析已登录用户名。
func (s *Server) currentUser(r *http.Request) string {
	if ck, err := r.Cookie(auth.CookieName); err == nil {
		if u, ok := s.opts.Auth.Verify(ck.Value); ok {
			return u
		}
	}
	return s.dingTalkUser(r)
}

func (s *Server) dingTalkUser(r *http.Request) string {
	if s.opts.DingTalk == nil {
		return ""
	}
	user, _ := s.opts.DingTalk.VerifyRequest(r)
	return user
}

// statusRecorder 包装 ResponseWriter，捕获写入的状态码。
// code 初始为 0；WriteHeader 或首次 Write 时记录实际状态码。
// 读取时调用 statusCode()：若仍为 0（handler 未显式写状态码）视为 200。
type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.code = code
	r.ResponseWriter.WriteHeader(code)
}

// Write 捕获首次隐式 200：handler 若直接调 Write 而不先 WriteHeader，
// 标准库会在底层写 200，这里同步记录，保证审计状态码正确。
func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.code == 0 {
		r.code = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// statusCode 返回捕获的状态码；未捕获（handler 既未 WriteHeader 也未 Write）时返回 200。
func (r *statusRecorder) statusCode() int {
	if r.code == 0 {
		return http.StatusOK
	}
	return r.code
}

// Handler 返回装配好的顶层 http.Handler。
func (s *Server) Handler() http.Handler { return s.handler }

// stationsHandler 返回站点下拉列表 {stations:[{id,name,is_default,analytics_configured}]}，绝不泄露 SK/base_url。
func (s *Server) stationsHandler(w http.ResponseWriter, _ *http.Request) {
	type stationView struct {
		ID                  string `json:"id"`
		Name                string `json:"name"`
		IsDefault           bool   `json:"is_default"`
		AnalyticsConfigured bool   `json:"analytics_configured"`
	}
	out := []stationView{}
	if s.opts.Deps.Stations != nil {
		defaultID := s.opts.Deps.Stations.Default().ID
		for _, st := range s.opts.Deps.Stations.All() {
			out = append(out, stationView{
				ID:                  st.ID,
				Name:                st.Name,
				IsDefault:           st.ID == defaultID,
				AnalyticsConfigured: st.HasAnalytics(),
			})
		}
	}
	_, _, envConfigured := resolveEnvAnalyticsTarget()
	writeJSON(w, map[string]any{
		"stations":                 out,
		"analytics_env_configured": envConfigured,
	})
}

// featuresHandler 返回已启用功能导航 {features:[{id,title,path}]}。
func (s *Server) featuresHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"features": s.shellNav(r)})
}

// visibleNav 按当前用户权限过滤导航项：超管全见；非超管仅保留有 PermLevel 的项；Authz==nil 时全见。
// 每项 Level 反映当前用户对该 feature 的权限：超管/无 Authz 固定 write，普通用户取 PermLevel。
func (s *Server) visibleNav(r *http.Request) []navItem {
	if s.opts.Authz == nil {
		return withLevel(s.nav, authz.LevelWrite)
	}
	user := s.currentUser(r)
	if s.isSuperAdmin(user) {
		return withLevel(s.nav, authz.LevelWrite)
	}
	var out []navItem
	for _, it := range s.nav {
		level, userOK := s.opts.Authz.PermLevel(user, it.ID)
		if userOK && level != "" {
			it.Level = level
			out = append(out, it)
		}
	}
	if out == nil {
		return []navItem{}
	}
	return out
}

// withLevel 返回 items 的副本，每项 Level 统一设为 level。
func withLevel(items []navItem, level string) []navItem {
	out := make([]navItem, len(items))
	for i, it := range items {
		it.Level = level
		out[i] = it
	}
	return out
}

// navGroup 是一组同分组的导航项，供 shell-nav.js 渲染分组侧栏。
type navGroup struct {
	Group string    `json:"group"`
	Order int       `json:"order"`
	Items []navItem `json:"items"`
}

// handleNav 把已启用 feature 按分组聚合后返回（分组按 order 升序，组内保挂载序）。
func (s *Server) handleNav(w http.ResponseWriter, r *http.Request) {
	nav := s.shellNav(r)
	byGroup := map[string]*navGroup{}
	for _, it := range nav {
		g := groupOf(it.ID)
		grp, ok := byGroup[g]
		if !ok {
			grp = &navGroup{Group: groupTitle(g), Order: groupOrder(g)}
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

// shellNav 返回新的菜单信息架构所需的导航项。旧 feature 仍挂载并保留权限，
// 但由合并入口代替独立菜单项。
func (s *Server) shellNav(r *http.Request) []navItem {
	raw := s.visibleNav(r)
	nav := make([]navItem, 0, len(raw)+10)
	for _, it := range raw {
		if !shellHiddenIDs[it.ID] {
			nav = append(nav, it)
		}
	}

	// 合并后的本地监控入口复用原 feature 的权限，不另建 RBAC 权限实体。
	if level := maxNavLevel(raw, "errmon", "latmon", "billingalert"); level != "" {
		nav = append(nav, navItem{ID: "error-monitor", Title: "错误监控", Path: "/f/errmon/", Level: level})
	}
	if level := maxNavLevel(raw, "datasource", "userbalance"); level != "" {
		nav = append(nav, navItem{ID: "balance-monitor", Title: "余额监控", Path: "/f/datasource/monitor", Level: level})
	}

	// 分析站是独立只读站点，当前嵌入票据只授予超级管理员。即使部署尚未配置 URL，
	// 也保留入口，让管理员看到明确的配置错误而不是误以为功能不存在。
	if s.isSuperAdmin(s.currentUser(r)) {
		nav = append(nav,
		 navItem{ID: "analytics-overview", Title: "经营总览", Path: "/analytics/embed?page=overview", Level: authz.LevelWrite},
		 navItem{ID: "analytics-rank", Title: "分类排行", Path: "/analytics/embed?page=rank", Level: authz.LevelWrite},
		 navItem{ID: "analytics-bills", Title: "账单中心", Path: "/analytics/embed?page=bills", Level: authz.LevelWrite},
		 navItem{ID: "analytics-logs", Title: "日志查询", Path: "/analytics/embed?page=logs", Level: authz.LevelWrite},
	)
	}

	// 监测站由数据源设置中的监控站点 registry 驱动；页面内部再按智力/可用性选择站点。
	if level := maxNavLevel(raw, "datasource"); level != "" {
		nav = append(nav,
		 navItem{ID: "probe-intelligence", Title: "智力监测", Path: "/f/mhome/monitor?kind=intelligence", Level: level},
		 navItem{ID: "probe-availability", Title: "可用性监测", Path: "/f/mhome/monitor?kind=availability", Level: level},
	)
	}

	if s.opts.Authz != nil && s.isSuperAdmin(s.currentUser(r)) {
		nav = append(nav, navItem{ID: "admin", Title: "用户与角色", Path: "/admin/", Level: authz.LevelWrite})
	}
	// 菜单顺序是产品信息架构的一部分，不能由 feature 挂载顺序间接决定。
	// 未登记的内部入口排在最后；当前 shellNav 已过滤掉不应展示的旧页面。
	order := map[string]int{
		"analytics-overview": 10, "analytics-rank": 20, "channel": 30, "analytics-bills": 40,
		"analytics-logs": 50, "error-monitor": 60, "balance-monitor": 70,
		"probe-intelligence": 80, "probe-availability": 90, "modeltest": 100, "benchmark": 110,
		"logsync": 120, "sqltpl": 130, "datasource": 140, "alert": 150, "admin": 160,
	}
	sort.SliceStable(nav, func(i, j int) bool {
		left, ok := order[nav[i].ID]
		if !ok {
			left = 999
		}
		right, ok := order[nav[j].ID]
		if !ok {
			right = 999
		}
		return left < right
	})
	return nav
}

func appendNavItem(groups map[string]*navGroup, id, title, path, level string) {
	g := groupOf(id)
	grp, ok := groups[g]
	if !ok {
		grp = &navGroup{Group: groupTitle(g), Order: groupOrder(g)}
		groups[g] = grp
	}
	for _, item := range grp.Items {
		if item.ID == id {
			return
		}
	}
	grp.Items = append(grp.Items, navItem{ID: id, Title: title, Path: path, Level: level})
}

func maxNavLevel(items []navItem, ids ...string) string {
	best := ""
	for _, id := range ids {
		for _, item := range items {
			if item.ID != id {
				continue
			}
			if item.Level == authz.LevelWrite {
				return authz.LevelWrite
			}
			if item.Level == authz.LevelRead {
				best = authz.LevelRead
			}
		}
	}
	return best
}

// handleDingTalkMiniAppLogin 使用一次性 authCode 换取本地 Bearer Session。
func (s *Server) handleDingTalkMiniAppLogin(w http.ResponseWriter, r *http.Request) {
	if s.opts.DingTalk == nil {
		http.Error(w, "DingTalk miniapp auth is not configured", http.StatusServiceUnavailable)
		return
	}
	var req struct {
		AuthCode string `json:"auth_code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	result, err := s.opts.DingTalk.Login(r.Context(), req.AuthCode)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	writeJSON(w, result)
}

// handleDingTalkMiniAppWebSession creates a short-lived one-time handoff for the Web SPA.
func (s *Server) handleDingTalkMiniAppWebSession(w http.ResponseWriter, r *http.Request) {
	if s.opts.DingTalk == nil {
		http.Error(w, "DingTalk miniapp auth is not configured", http.StatusServiceUnavailable)
		return
	}
	value := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(value, "Bearer ") {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	code, ok := s.opts.DingTalk.CreateWebHandoff(strings.TrimSpace(strings.TrimPrefix(value, "Bearer ")))
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	writeJSON(w, map[string]string{
		"path": "/api/dingtalk/miniapp/web-login?code=" + url.QueryEscape(code),
	})
}

// handleDingTalkMiniAppWebLogin consumes a one-time code and establishes the normal Web cookie.
func (s *Server) handleDingTalkMiniAppWebLogin(w http.ResponseWriter, r *http.Request) {
	if s.opts.DingTalk == nil || s.opts.Auth == nil {
		http.Error(w, "DingTalk miniapp auth is not configured", http.StatusServiceUnavailable)
		return
	}
	username, ok := s.opts.DingTalk.ConsumeWebHandoff(r.URL.Query().Get("code"))
	if !ok {
		http.Error(w, "invalid or expired web handoff", http.StatusUnauthorized)
		return
	}
	expiresAt := time.Now().Add(12 * time.Hour)
	http.SetCookie(w, &http.Cookie{
		Name: auth.CookieName, Value: s.opts.Auth.Sign(username, expiresAt), Path: "/",
		Expires: expiresAt, HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, "/app/", http.StatusFound)
}

// handleDingTalkMiniAppBootstrap 返回小程序启动所需的用户、权限和站点摘要。
func (s *Server) handleDingTalkMiniAppBootstrap(w http.ResponseWriter, r *http.Request) {
	type stationView struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	stations := []stationView{}
	if s.opts.Deps.Stations != nil {
		for _, st := range s.opts.Deps.Stations.All() {
			stations = append(stations, stationView{ID: st.ID, Name: st.Name})
		}
	}
	writeJSON(w, map[string]any{
		"user":     map[string]string{"username": s.currentUser(r)},
		"features": s.visibleNav(r),
		"stations": stations,
	})
}

// handleSessionKeepalive 为外壳续期有效会话，失效会返回 401，不把登录页塞进 iframe 或 fetch。
func (s *Server) handleSessionKeepalive(w http.ResponseWriter, r *http.Request) {
	if s.opts.Auth == nil {
		http.Error(w, "auth unavailable", http.StatusServiceUnavailable)
		return
	}
	ck, err := r.Cookie(auth.CookieName)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	user, exp, ok := s.opts.Auth.VerifyWithExpiry(ck.Value)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if time.Until(exp) <= auth.SessionTTL()/2 {
		next := time.Now().Add(auth.SessionTTL())
		http.SetCookie(w, &http.Cookie{
			Name: auth.CookieName, Value: s.opts.Auth.Sign(user, next), Path: "/",
			Expires: next, HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode,
		})
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleLogout 清除会话 cookie 并 302 跳 /login。
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: auth.CookieName, Value: "", Path: "/",
		MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, "/login", http.StatusFound)
}

// handleRoot 把 / 重定向到持久化 SPA 外壳。
func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/app/", http.StatusFound)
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

// mustAppSub 返回 React SPA 的 app/ 子文件系统。
func mustAppSub() fs.FS {
	sub, err := fs.Sub(staticFS, "static/app")
	if err != nil {
		panic(err)
	}
	return sub
}
