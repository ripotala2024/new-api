// Package httpapi 对外提供 REST 端点与静态资源。
//
// # 权限只有两档
//
// 持有有效 session 即管理员，否则是普通用户（未登录）。没有中间态。
// 管理员独占：检测历史页、手工触发、原始 JSON、11 维明细、tokenAudit、
// 完整错因。普通用户拿到判定、总分、趋势与归因结论。
//
// # 脱敏在服务端
//
// 所有返回检测记录的 handler 必须经 SanitizeRun 出口。不在各 handler 里
// 各写一遍筛选：漏一处就是数据泄漏，而新增端点时漏掉几乎是必然的。
package httpapi

import (
	"log/slog"
	"net/http"

	"github.com/QuantumNous/new-api/cctest-probe/internal/settings"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// NewServer 装配路由。
//
// 用标准库 ServeMux：Go 1.22+ 支持方法前缀与路径参数，这个规模的路由表
// 不需要第三方 router。
func NewServer(live *settings.Live, st *store.Store, trigger Trigger,
	availTrigger AvailTrigger, auth *Auth, logger *slog.Logger) http.Handler {
	s := &Server{live: live, store: st, trigger: trigger,
		availTrigger: availTrigger, auth: auth, logger: logger}

	mux := http.NewServeMux()

	// 健康检查。免鉴权是刚性要求：k8s 探针不带 cookie。
	mux.HandleFunc("GET /api/healthz", s.handleHealthz)

	// 无需鉴权（内容按角色脱敏）
	mux.HandleFunc("POST /api/login", auth.Login)
	mux.HandleFunc("POST /api/logout", auth.Logout)
	mux.HandleFunc("GET /api/session", s.handleSession)
	mux.HandleFunc("GET /api/config", s.handleConfig)
	mux.HandleFunc("GET /api/overview", s.handleOverview)
	mux.HandleFunc("GET /api/detail", s.handleDetail)
	mux.HandleFunc("GET /api/runs", s.handleRuns)
	// 可用性看板与探针序列同为双角色：可用率是对外的信任背书，
	// 内部细节（错因、状态码、上游协议）由 SanitizeProbe 挡住。
	mux.HandleFunc("GET /api/availability", s.handleAvailability)
	mux.HandleFunc("GET /api/availability/probes", s.handleAvailabilityProbes)

	// 仅管理员
	mux.Handle("GET /api/history", auth.RequireAdmin(http.HandlerFunc(s.handleHistory)))
	mux.Handle("GET /api/runs/{id}/raw", auth.RequireAdmin(http.HandlerFunc(s.handleRunRaw)))
	mux.Handle("POST /api/probe", auth.RequireAdmin(http.HandlerFunc(s.handleProbe)))
	mux.Handle("POST /api/probe-all", auth.RequireAdmin(http.HandlerFunc(s.handleProbeAll)))
	mux.Handle("POST /api/availability/probe", auth.RequireAdmin(http.HandlerFunc(s.handleAvailabilityProbe)))
	mux.Handle("POST /api/availability/probe-all", auth.RequireAdmin(http.HandlerFunc(s.handleAvailabilityProbeAll)))
	// 配置页读写。GET 也要鉴权：它回传档位节奏、模型清单与变更历史，
	// 而这些对公开面没有用处，只会多暴露一层内部结构。
	mux.Handle("GET /api/settings", auth.RequireAdmin(http.HandlerFunc(s.handleGetSettings)))
	mux.Handle("POST /api/settings", auth.RequireAdmin(http.HandlerFunc(s.handleSaveSettings)))

	// 未注册的 /api/* 一律 404，不要落到 SPA fallback 去——
	// 否则前端拿到一份 HTML 当 JSON 解析，错误信息会毫无头绪。
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSONError(w, http.StatusNotFound, "接口不存在")
	})

	return mux
}

// NewServerWithStatic 在 API 之外挂载前端静态资源。
//
// 与 NewServer 分开是为了让端点测试不依赖前端构建产物：
// 测试用 NewServer，生产用这个。
func NewServerWithStatic(live *settings.Live, st *store.Store, trigger Trigger,
	availTrigger AvailTrigger, auth *Auth,
	logger *slog.Logger, static http.Handler) http.Handler {
	api := NewServer(live, st, trigger, availTrigger, auth, logger)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.Path) >= 4 && r.URL.Path[:4] == "/api" {
			api.ServeHTTP(w, r)
			return
		}
		static.ServeHTTP(w, r)
	})
}
