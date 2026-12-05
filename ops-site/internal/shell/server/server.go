// Package server 组装 net/http mux，挂载 Feature + 静态资源 + 登录。
package server

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/authz"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/dingtalk"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
	"golang.org/x/time/rate"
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
	opts            Options
	mux             *http.ServeMux
	handler         http.Handler
	jobs            []jobs.Job
	nav             []navItem // 已挂载 feature 的导航项（按挂载顺序）
	analyticsClient *http.Client
	dingTalkLoginLimiter *rate.Limiter
	dingTalkAdminMu sync.Mutex
	dingTalkDiagMu sync.Mutex
	dingTalkLastLogin *dingTalkLoginObservation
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
	s := &Server{opts: opts, mux: http.NewServeMux(), dingTalkLoginLimiter: rate.NewLimiter(5, 20)}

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
	s.mux.HandleFunc("GET /api/dingtalk/miniapp/session", s.handleDingTalkMiniAppSession)
	s.mux.HandleFunc("GET /api/dingtalk/miniapp/bootstrap", s.handleDingTalkMiniAppBootstrap)
	s.mux.HandleFunc("GET /api/dingtalk/miniapp/web-session", s.handleDingTalkMiniAppWebSession)
	s.mux.HandleFunc("GET /api/dingtalk/miniapp/web-login", s.handleDingTalkMiniAppWebLogin)
	s.mux.HandleFunc("GET /api/dingtalk/miniapp/reauth", s.handleDingTalkMiniAppReauth)
	// React SPA 入口：外壳自身受认证保护，静态资源继续由 /static/ 提供。
	s.mux.HandleFunc("GET /app", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/app/", http.StatusPermanentRedirect)
	})
	s.mux.Handle("/app/", http.StripPrefix("/app/", http.FileServer(http.FS(mustAppSub()))))
	// 受保护的共享端点：站点下拉列表（仅 {id,name}，不含 SK），各 feature UI 复用。
	s.mux.HandleFunc("GET /api/stations", s.stationsHandler)
	// 受保护的共享端点：已启用功能导航与当前账号身份/细粒度权限。
	// /api/features 返回 {features:[{id,title,path}]}；/api/nav 返回裸数组，供侧栏渲染；
	// /api/me 返回当前登录用户信息（含真实姓名）及完整细粒度权限映射。
	s.mux.HandleFunc("GET /api/features", s.featuresHandler)
	s.mux.HandleFunc("GET /api/nav", s.handleNav)
	s.mux.HandleFunc("GET /api/me", s.handleMe)
	s.mux.HandleFunc("GET /analytics/embed", s.analyticsEmbed)
	// 外壳会话保活：有效会话临近过期时滚动续期，失效时返回 401 供顶层处理。
	s.mux.HandleFunc("GET /api/session/keepalive", s.handleSessionKeepalive)
	// 退出登录：清会话 cookie 后跳登录页（带合法 cookie 才能到达，符合登录态退出语义）。
	s.mux.HandleFunc("POST /logout", s.handleLogout)
	if s.opts.Authz != nil && s.opts.Deps.HasPerm == nil {
		s.opts.Deps.HasPerm = s.requestHasPerm
	}
	for _, f := range opts.AllFeatures {
		f.Mount(muxRouter{mux: s.mux, prefix: "/f/" + f.ID()}, s.opts.Deps)
		// 可选扩展：需要根路径路由的功能（如 datasource 反代 Next.js 的 /_next/ 资源）。
		if rm, ok := f.(shell.RootMounter); ok {
			rm.MountRoot(muxRouter{mux: s.mux, prefix: ""}, s.opts.Deps)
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

	s.registerErrorAttributionDelivery()
	s.handler = s.gate()
	return s
}

// gate 包一层中间件：/login 与 /static/ 放行，其余过 Auth.Require + authzGate。
func (s *Server) gate() http.Handler {
	protected := s.opts.Auth.Require(http.HandlerFunc(s.authzGate))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" || strings.HasPrefix(r.URL.Path, "/static/") ||
			r.URL.Path == "/api/dingtalk/miniapp/login" || r.URL.Path == "/api/dingtalk/miniapp/session" || r.URL.Path == "/api/dingtalk/miniapp/web-login" ||
			r.URL.Path == "/api/session/keepalive" || r.URL.Path == "/api/dingtalk/miniapp/reauth" {
			s.mux.ServeHTTP(w, r)
			return
		}
		// Bearer Session 供钉钉小程序直接访问现有 feature API，并继续经过同一套 RBAC。
		user := s.dingTalkUser(r)
		miniapp := r.Header.Get("X-Ops-Miniapp") == "1" || strings.HasPrefix(r.URL.Path, "/api/dingtalk/miniapp/")
		if user != "" {
			if _, _, ok := s.userPermMap(user); !ok {
				miniappError(w, http.StatusForbidden, "account_disabled", "运管账号不存在或已停用")
				return
			}
			s.authzGate(w, withVerifiedDingTalkUser(r, user))
			return
		}
		// 小程序请求不允许降级为浏览器 Cookie 或 HTML 登录页。
		// 不影响外站代理自身携带的 Authorization 头。
		if miniapp {
			miniappError(w, http.StatusUnauthorized, "session_expired", "登录已过期")
			return
		}
		if ck, err := r.Cookie(auth.CookieName); err == nil && strings.HasPrefix(ck.Value, "dt.") {
			if user, ok := s.opts.DingTalk.VerifyWebCookie(ck.Value); ok {
				if _, _, enabled := s.userPermMap(user); enabled {
					s.authzGate(w, withVerifiedDingTalkUser(r, user))
					return
				}
			}
			if r.Method == http.MethodGet && r.URL.Path == "/app/" && r.URL.Query().Get("client") == "dingtalk" {
				http.Redirect(w,r,miniappReauthPath,http.StatusFound)
				return
			}
			http.Error(w, "DingTalk session expired or revoked", http.StatusUnauthorized)
			return
		}
		// An expired/missing miniapp WebView session must not fall back to an
		// unrelated ordinary browser cookie or show a password login form.
		if r.Method == http.MethodGet && r.URL.Path == "/app/" && r.URL.Query().Get("client") == "dingtalk" {
			http.Redirect(w,r,miniappReauthPath,http.StatusFound)
			return
		}
		protected.ServeHTTP(w, r)
	})
}

// authzGate 在登录已通过后执行 RBAC 鉴权与审计写入。
// Authz==nil 时退化为直接转发（旧行为）。
func (s *Server) authzGate(w http.ResponseWriter, r *http.Request) {
	// 旧页面导航只进入 SPA；实际业务 API、代理与 iframe 仍经过原 RBAC 网关。
	if target, ok := legacyNavigationTarget(r); ok {
		if s.opts.Authz != nil && s.currentUser(r) != s.opts.AdminUser {
			if _, _, userOK := s.userPermMap(s.currentUser(r)); !userOK {
				http.Redirect(w, r, "/login", http.StatusFound)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Location", target)
		w.WriteHeader(http.StatusFound)
		return
	}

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
			if featureID == "datasource" {
				_, auditID := s.datasourcePermLevelForRequest(r, nil)
				if auditID != "" {
					featureID = auditID
				}
			}
			s.serveWithAudit(w, r, user, featureID)
			return
		}
		s.mux.ServeHTTP(w, r)
		return
	}

	// /_next/* 根静态资源反代：按 Referer / Cookie 校验关联或监测站点访问权限，防止越权旁路。
	if strings.HasPrefix(strings.ToLower(r.URL.Path), "/_next/") {
		perms, _, userOK := s.userPermMap(user)
		if !userOK {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		if !s.allowRootNextRequest(r, perms) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		s.mux.ServeHTTP(w, r)
		return
	}

	// 非 /f/ 路径（如 /api/nav、/api/me、/api/features、/analytics/embed 等）：放行给各 handler 自校。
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
	perms, _, userOK := s.userPermMap(user)
	if !userOK {
		// 用户不存在或已禁用：重定向登录。
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}

	var level string
	auditFeatureID := featureID
	switch featureID {
	case "datasource":
		level, auditFeatureID = s.datasourcePermLevelForRequest(r, perms)
	case "logaggr":
		level = resolvePermLevel(perms, "logaggr")
		// 报错监控详情抽屉依赖 /f/logaggr/api/trace 查链路；有报错监控权限时自动放行只读。
		if !isWrite && level == "" && resolvePermLevel(perms, "errmon") != "" {
			level = authz.LevelRead
		}
	default:
		level = resolvePermLevel(perms, featureID)
	}
	if !authz.Allow(level, r.Method) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	// 放行，写请求审计。
	if isWrite {
		s.serveWithAudit(w, r, user, auditFeatureID)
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

type verifiedDingTalkUserKey struct{}

func withVerifiedDingTalkUser(r *http.Request, user string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), verifiedDingTalkUserKey{}, user))
}

// VerifiedDingTalkUser returns the identity already authenticated for this request.
func VerifiedDingTalkUser(r *http.Request) string {
	user, _ := r.Context().Value(verifiedDingTalkUserKey{}).(string)
	return user
}

// currentUser 优先使用已验证的小程序身份，避免 WebView Cookie 覆盖 Bearer 用户。
func (s *Server) currentUser(r *http.Request) string {
	if user := VerifiedDingTalkUser(r); user != "" {
		return user
	}
	if user := s.dingTalkUser(r); user != "" {
		return user
	}
	if r.Header.Get("X-Ops-Miniapp") == "1" {
		return ""
	}
	if ck, err := r.Cookie(auth.CookieName); err == nil {
		if strings.HasPrefix(ck.Value, "dt.") {
			u, _ := s.opts.DingTalk.VerifyWebCookie(ck.Value)
			return u
		}
		if u, ok := s.opts.Auth.Verify(ck.Value); ok {
			return u
		}
	}
	return ""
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
	_, _, envConfigured := s.resolveEnvAnalyticsFallback()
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

// handleMe 返回当前登录账号信息（含员工真实姓名）及细粒度有效权限映射，供 SPA 外壳与子页使用。
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user := s.currentUser(r)
	perms, full, userOK := s.userPermMap(user)
	if !userOK {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	isSuper := s.opts.Authz == nil || s.isSuperAdmin(user)
	realName := ""
	roleName := ""
	if isSuper {
		roleName = "超级管理员"
	} else if s.opts.Authz != nil {
		if u, ok := s.opts.Authz.UserByUsername(user); ok {
			realName = u.RealName
			roleName = u.RoleName
		}
	}
	writeJSON(w, map[string]any{
		"username":         user,
		"real_name":        realName,
		"role_name":        roleName,
		"is_super_admin":   isSuper,
		"perms":            s.buildEffectivePermsForMe(perms, full),
		"has_linked_sites": s.hasMountedFeature("datasource") && s.userHasLinkedSiteAccess(perms, full),
		"has_ops_sites":    s.hasVisibleOpsSites(perms, full),
		"is_dingtalk_webview": s.isDingTalkWebView(r,user),
	})
}

// shellNav 返回新的菜单信息架构所需的导航项。旧 feature 仍挂载并保留权限，
// 菜单可见性与权限级别均按细粒度权限目录判定（并兼容存量角色旧 datasource 权限）。
func (s *Server) shellNav(r *http.Request) []navItem {
	user := s.currentUser(r)
	perms, full, userOK := s.userPermMap(user)
	if !userOK {
		return []navItem{}
	}

	levelFor := func(permID string) string {
		if full {
			return authz.LevelWrite
		}
		return resolvePermLevel(perms, permID)
	}

	nav := make([]navItem, 0, len(s.nav)+12)
	for _, it := range s.nav {
		if shellHiddenIDs[it.ID] {
			continue
		}
		if it.ID == "datasource" {
			dsLevel := maxLevel(
				levelFor(permDatasourceOperate),
				levelFor(permDatasourceUpstream),
				levelFor(permDatasourceLinked),
				levelFor(permDatasourceOps),
				levelFor(permDatasourceMonitorSites),
			)
			if dsLevel != "" {
				it.Level = dsLevel
				nav = append(nav, it)
			}
			continue
		}
		if lvl := levelFor(it.ID); lvl != "" {
			it.Level = lvl
			nav = append(nav, it)
		}
	}

	// 错误监控合并入口：有任一子模块权限即可见，默认落到第一个有权的子 Tab。
	errLevel := ""
	errPath := ""
	for _, sub := range []struct {
		id   string
		path string
	}{
		{id: "errmon", path: "/f/errmon/"},
		{id: "latmon", path: "/f/latmon/"},
		{id: "billingalert", path: "/f/billingalert/"},
	} {
		if !s.hasMountedFeature(sub.id) {
			continue
		}
		if lvl := levelFor(sub.id); lvl != "" {
			errLevel = maxLevel(errLevel, lvl)
			if errPath == "" {
				errPath = sub.path
			}
		}
	}
	if errLevel != "" {
		nav = append(nav, navItem{ID: "error-monitor", Title: "错误监控", Path: errPath, Level: errLevel})
	}

	// 余额监控合并入口：渠道余额（datasource-monitor）与用户余额（userbalance）独立授权。
	balLevel := ""
	balPath := ""
	if s.hasMountedFeature("datasource") {
		if lvl := levelFor(permDatasourceMonitor); lvl != "" {
			balLevel = maxLevel(balLevel, lvl)
			balPath = "/f/datasource/monitor"
		}
	}
	if s.hasMountedFeature("userbalance") {
		if lvl := levelFor("userbalance"); lvl != "" {
			balLevel = maxLevel(balLevel, lvl)
			if balPath == "" {
				balPath = "/f/userbalance/"
			}
		}
	}
	if balLevel != "" {
		nav = append(nav, navItem{ID: "balance-monitor", Title: "余额监控", Path: balPath, Level: balLevel})
	}

	// 分析站 4 个页面：超管默认全见；非超管按角色勾选的 analytics-* 细粒度权限开放。
	for _, ap := range []struct {
		id    string
		title string
		path  string
	}{
		{id: permAnalyticsOverview, title: "经营总览", path: "/analytics/embed?page=overview"},
		{id: permAnalyticsRank, title: "分类排行", path: "/analytics/embed?page=rank"},
		{id: permAnalyticsBills, title: "账单中心", path: "/analytics/embed?page=bills"},
		{id: permAnalyticsLogs, title: "日志查询", path: "/analytics/embed?page=logs"},
	} {
		if lvl := levelFor(ap.id); lvl != "" {
			nav = append(nav, navItem{ID: ap.id, Title: ap.title, Path: ap.path, Level: lvl})
		}
	}

	// Error cleanup is a production mutation, not a role-delegatable log query.
	if full {
		nav = append(nav, navItem{ID: permAnalyticsErrorGovernance, Title: "错误归因", Path: "/analytics/embed?page=error-governance", Level: authz.LevelWrite})
	}

	// 监测站入口：与数据源设置解耦，按 probe-intelligence / probe-availability 独立授权（兼容旧 datasource）。
	if s.hasMountedFeature("datasource") {
		if lvl := levelFor(permProbeIntelligence); lvl != "" {
			nav = append(nav, navItem{ID: permProbeIntelligence, Title: "智力监测", Path: "/f/mhome/monitor?kind=intelligence", Level: lvl})
		}
		if lvl := levelFor(permProbeAvailability); lvl != "" {
			nav = append(nav, navItem{ID: permProbeAvailability, Title: "可用性监测", Path: "/f/mhome/monitor?kind=availability", Level: lvl})
		}
	}

	// 运维系统入口：存在当前用户有权访问的已上线运维站点时暴露。
	if s.hasVisibleOpsSites(perms, full) {
		opsLevel := authz.LevelRead
		if full {
			opsLevel = authz.LevelWrite
		}
		nav = append(nav, navItem{ID: "ops-sites", Title: "运维系统", Path: "/f/datasource/ops-view", Level: opsLevel})
	}

	if s.opts.Authz != nil && s.isSuperAdmin(user) {
		nav = append(nav, navItem{ID: "admin", Title: "用户与角色", Path: "/admin/", Level: authz.LevelWrite})
		if s.opts.DingTalk.IsManaged() {
			nav = append(nav, navItem{ID: "dingtalk-admin", Title: "钉钉应用管理", Path: "/admin/dingtalk", Level: authz.LevelWrite})
		}
	}
	// 菜单顺序是产品信息架构的一部分，不能由 feature 挂载顺序间接决定。
	// 未登记的内部入口排在最后；当前 shellNav 已过滤掉不应展示的旧页面。
	order := map[string]int{
		"analytics-overview": 10, "analytics-rank": 20, "channel": 30, "analytics-bills": 40,
		"analytics-logs": 50, "error-monitor": 60, "analytics-error-governance": 65, "balance-monitor": 70,
		"probe-intelligence": 80, "probe-availability": 90, "modeltest": 100, "benchmark": 110,
		"logsync": 120, "sqltpl": 130, "datasource": 140, "ops-sites": 145, "alert": 150, "admin": 160, "dingtalk-admin": 170,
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

// miniappError keeps native clients out of browser redirects and avoids leaking upstream auth details.
func miniappError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "error": message})
}

// handleDingTalkMiniAppLogin 使用一次性 authCode 换取本地 Bearer Session。
type dingTalkLoginObservation struct {
	TS int64 `json:"ts"`
	dingtalk.LoginDiagnostic
}

func (s *Server) observeDingTalkLogin(d dingtalk.LoginDiagnostic) {
	s.dingTalkDiagMu.Lock()
	s.dingTalkLastLogin = &dingTalkLoginObservation{TS:time.Now().Unix(), LoginDiagnostic:d}
	s.dingTalkDiagMu.Unlock()
	// Do not log authorization codes, tokens, upstream URLs, identities or raw errors.
	s.opts.Logger.Info("dingtalk miniapp login", "state",d.State,"stage",d.Stage,"code",d.Code,"platform_code",d.PlatformCode,"upstream_http_status",d.HTTPStatus)
}

func (s *Server) dingTalkLoginFailure(w http.ResponseWriter,r *http.Request,status int,err error) {
	d := dingtalk.DescribeLoginFailure(err)
	s.observeDingTalkLogin(d)
	// DingTalk native httpRequest can hide every non-2xx response body behind error 19.
	// Only the explicit v3 login protocol returns handled failures as JSON state=error;
	// no session token is issued and all protected endpoints retain HTTP/RBAC semantics.
	if r.Header.Get("X-Ops-Auth-Protocol") == "3" {
		writeJSON(w,d)
		return
	}
	legacyCode:=d.Code
	switch {
	case errors.Is(err,dingtalk.ErrUnmappedUser):
		legacyCode="unmapped_user"
	case !errors.Is(err,dingtalk.ErrNotConfigured):
		legacyCode="login_failed"
	}
	miniappError(w,status,legacyCode,d.Message)
}

func (s *Server) handleDingTalkMiniAppLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.opts.DingTalk == nil {
		s.dingTalkLoginFailure(w,r,http.StatusServiceUnavailable,dingtalk.ErrNotConfigured)
		return
	}
	authCode, failure := readDingTalkAuthCode(w,r)
	if failure != nil {
		s.observeDingTalkLogin(dingtalk.LoginDiagnostic{State:"error",Stage:"server_login",Code:failure.code,Message:failure.message})
		miniappError(w, http.StatusBadRequest, failure.code, failure.message)
		return
	}
	if s.dingTalkLoginLimiter != nil && !s.dingTalkLoginLimiter.Allow() {
		miniappError(w, http.StatusTooManyRequests, "rate_limited", "登录请求过多，请稍后重试")
		return
	}
	result, err := s.opts.DingTalk.Login(r.Context(), authCode)
	switch {
	case errors.Is(err, dingtalk.ErrPendingApproval):
		d := dingtalk.LoginDiagnostic{State:"pending",Stage:"binding",Code:"binding_pending",Message:"绑定申请已提交，请等待管理员审批"}
		s.observeDingTalkLogin(d)
		writeJSON(w, d)
		return
	case errors.Is(err, dingtalk.ErrBindingBlocked),errors.Is(err,dingtalk.ErrAccountDisabled):
		d:=dingtalk.LoginDiagnostic{State:"blocked",Stage:"binding",Code:"binding_blocked",Message:"绑定申请被拒绝或已撤销，或运管账号已停用，请联系管理员"}
		s.observeDingTalkLogin(d)
		writeJSON(w,d)
		return
	case errors.Is(err, dingtalk.ErrNotConfigured):
		s.dingTalkLoginFailure(w,r,http.StatusServiceUnavailable,err)
		return
	case errors.Is(err, dingtalk.ErrUnmappedUser):
		s.dingTalkLoginFailure(w,r,http.StatusForbidden,err)
		return
	case err!=nil:
		s.dingTalkLoginFailure(w,r,http.StatusUnauthorized,err)
		return
	}
	if _, _, ok := s.userPermMap(result.Username); !ok {
		d:=dingtalk.LoginDiagnostic{State:"blocked",Stage:"binding",Code:"account_disabled",Message:"运管账号不存在或已停用"}
		s.observeDingTalkLogin(d)
		if r.Header.Get("X-Ops-Auth-Protocol")=="3" { writeJSON(w,d) } else { miniappError(w,http.StatusForbidden,d.Code,d.Message) }
		return
	}
	s.observeDingTalkLogin(dingtalk.LoginDiagnostic{State:"ok",Stage:"binding",Code:"authenticated",Message:"身份验证及绑定检查通过"})
	writeJSON(w, result)
}

// handleDingTalkMiniAppSession is a status-only probe for SDKs that mask HTTP error status.
func (s *Server) handleDingTalkMiniAppSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	state := "expired"
	if user := s.dingTalkUser(r); user != "" {
		state = "valid"
		if _, _, ok := s.userPermMap(user); !ok {
			state = "forbidden"
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]string{"state": state})
}

// miniappNav adds individually authorized linked systems to the same SPA menu.
func (s *Server) miniappNav(r *http.Request) []navItem {
	items := s.shellNav(r)
	if !s.hasMountedFeature("datasource") {
		return items
	}
	for _, site := range s.listLinkedSitesSummary() {
		if !site.Enabled || site.Category == "ops" {
			continue
		}
		perm := linkedSitePermID(site.ID)
		if s.requestHasPerm(r, perm, authz.LevelRead) {
			items = append(items, navItem{
				ID: perm, Title: site.Name, Path: "/f/datasource/view?id=" + strconv.FormatInt(site.ID, 10),
				Level: authz.LevelRead,
			})
		}
	}
	return items
}

// miniappTargetAllowed accepts only visible SPA routes and explicitly authorized monitoring subpages.
// Arbitrary URLs, proxy paths, APIs and raw redirect destinations are never accepted.
func (s *Server) miniappTargetAllowed(r *http.Request, target string) bool {
	if target == miniappWorkspaceTarget {
		_,_,ok:=s.userPermMap(s.currentUser(r))
		return s.opts.DingTalk.IsManaged() && ok
	}
	if target == "" {
		return true
	}
	for _, item := range s.miniappNav(r) {
		if item.Path == target {
			return true
		}
	}
	subpages := map[string]string{
		"/f/errmon/":           "errmon",
		"/f/latmon/":           "latmon",
		"/f/billingalert/":     "billingalert",
		"/f/userbalance/":      "userbalance",
		"/f/datasource/monitor": permDatasourceMonitor,
	}
	if perm, ok := subpages[target]; ok {
		feature := perm
		if perm == permDatasourceMonitor {
			feature = "datasource"
		}
		return s.hasMountedFeature(feature) && s.requestHasPerm(r, perm, authz.LevelRead)
	}
	if strings.HasPrefix(target, "/f/errmon/detail?event=") {
		id, err := strconv.ParseInt(strings.TrimPrefix(target, "/f/errmon/detail?event="), 10, 64)
		return err == nil && id > 0 && s.hasMountedFeature("errmon") && s.requestHasPerm(r, "errmon", authz.LevelRead)
	}
	if strings.HasPrefix(target, "/f/latmon/?event=") {
		id, err := strconv.ParseInt(strings.TrimPrefix(target, "/f/latmon/?event="), 10, 64)
		return err == nil && id > 0 && s.hasMountedFeature("latmon") && s.requestHasPerm(r, "latmon", authz.LevelRead)
	}
	return false
}

// handleDingTalkMiniAppWebSession binds an authorized SPA target to the one-time handoff.
func (s *Server) handleDingTalkMiniAppWebSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.opts.DingTalk == nil {
		miniappError(w, http.StatusServiceUnavailable, "not_configured", "钉钉免登未配置")
		return
	}
	target := r.URL.Query().Get("target")
	if !s.miniappTargetAllowed(r, target) {
		miniappError(w, http.StatusForbidden, "forbidden_target", "无权访问该页面")
		return
	}
	value := strings.TrimSpace(r.Header.Get("Authorization"))
	code, ok := s.opts.DingTalk.CreateWebHandoffForTarget(strings.TrimSpace(strings.TrimPrefix(value, "Bearer ")), target)
	if !ok {
		miniappError(w, http.StatusUnauthorized, "session_expired", "登录已过期")
		return
	}
	writeJSON(w, map[string]string{
		"path": "/api/dingtalk/miniapp/web-login?code=" + url.QueryEscape(code),
	})
}

// handleDingTalkMiniAppWebLogin consumes a one-time code and establishes the normal Web cookie.
func (s *Server) handleDingTalkMiniAppWebLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if s.opts.DingTalk == nil || s.opts.Auth == nil {
		http.Error(w, "DingTalk miniapp auth is not configured", http.StatusServiceUnavailable)
		return
	}
	username, target, webToken, expiresAt, ok := s.opts.DingTalk.ConsumeWebSession(r.URL.Query().Get("code"))
	if !ok {
		if r.URL.Query().Get("client")=="dingtalk" {
			// A native WebView may reload its original src after being suspended.
			// A consumed/expired handoff is never a credential again. Only an
			// independently valid, current scoped WebView cookie can resume it.
			if ck,err:=r.Cookie(auth.CookieName);err==nil {
				if user,valid:=s.opts.DingTalk.VerifyWebCookie(ck.Value);valid {
					if _,_,enabled:=s.userPermMap(user);enabled {
						check:=withVerifiedDingTalkUser(r,user)
						s.opts.Logger.Info("dingtalk webview resume", "state","cookie_reused")
						w.Header().Set("Location",shell.AppPath+"?client=dingtalk#"+url.PathEscape(s.miniappWorkspaceStart(check)))
						w.WriteHeader(http.StatusFound)
						return
					}
				}
			}
			s.opts.Logger.Info("dingtalk webview resume", "state","reauth_required")
			http.Redirect(w,r,miniappReauthPath,http.StatusFound)
			return
		}
		http.Error(w, "invalid or expired web handoff", http.StatusUnauthorized)
		return
	}
	if _, _, ok := s.userPermMap(username); !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if webToken == "" {
		// Only explicit legacy Authenticator fixtures use this path. Managed deployments
		// always issue a revocable scoped credential.
		expiresAt = time.Now().Add(auth.SessionTTL())
		webToken = s.opts.Auth.Sign(username, expiresAt)
	}
	cookie := &http.Cookie{
		Name: auth.CookieName, Value: webToken, Path: "/",
		// DingTalk always uses an HTTPS public endpoint, including when TLS terminates at WAF.
		Expires: expiresAt, HttpOnly: true, Secure: strings.HasPrefix(webToken, "dt.") || r.TLS != nil, SameSite: http.SameSiteLaxMode,
	}
	// Max-Age avoids premature client-side expiry from mobile clock skew.
	// It never extends the server-verified native session or key-rotation grace.
	if strings.HasPrefix(webToken,"dt.") {
		remaining:=int(time.Until(expiresAt)/time.Second)
		if remaining<=0 {
			if r.URL.Query().Get("client")=="dingtalk" {
				http.Redirect(w,r,miniappReauthPath,http.StatusFound)
			} else {
				http.Error(w,"expired web session",http.StatusUnauthorized)
			}
			return
		}
		cookie.MaxAge=remaining
	}
	// 兑换时再次按当前权限检查目的页，防止发码后撤权。
	check := r.Clone(r.Context())
	check.Header.Del("Authorization")
	check.Header.Del("Cookie")
	check.AddCookie(cookie)
	if !s.miniappTargetAllowed(check, target) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	http.SetCookie(w, cookie)
	location := shell.AppPath
	if target == miniappWorkspaceTarget {
		// Presentation marker only: the server has just issued a scoped dt.* cookie.
		location += "?client=dingtalk#" + url.PathEscape(s.miniappWorkspaceStart(check))
	} else if target != "" {
		location += "#" + url.PathEscape(target)
	}
	w.Header().Set("Location", location)
	w.WriteHeader(http.StatusFound)
}

// handleDingTalkMiniAppBootstrap returns the same navigation and effective permissions as the SPA.
func (s *Server) handleDingTalkMiniAppBootstrap(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user := s.currentUser(r)
	perms, full, ok := s.userPermMap(user)
	if !ok {
		miniappError(w, http.StatusForbidden, "account_disabled", "运管账号不存在或已停用")
		return
	}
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
		"user": map[string]string{"username": user},
		"features": s.miniappNav(r),
		"perms": s.buildEffectivePermsForMe(perms, full),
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
	if strings.HasPrefix(ck.Value, "dt.") {
		if user, ok := s.opts.DingTalk.VerifyWebCookie(ck.Value); ok {
			if _, _, enabled := s.userPermMap(user); enabled {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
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
