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

	"github.com/QuantumNous/new-api/cctest-probe/internal/manualimg"
	"github.com/QuantumNous/new-api/cctest-probe/internal/settings"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// NewServer 装配路由。
//
// 用标准库 ServeMux：Go 1.22+ 支持方法前缀与路径参数，这个规模的路由表
// 不需要第三方 router。
func NewServer(live *settings.Live, st *store.Store, trigger Trigger,
	availTrigger AvailTrigger, cat Catalog, auth *Auth,
	images *manualimg.Store, logger *slog.Logger) http.Handler {
	s := &Server{live: live, store: st, trigger: trigger,
		availTrigger: availTrigger, catalog: cat, auth: auth,
		images: images, logger: logger}

	mux := http.NewServeMux()

	// 健康检查。免鉴权是刚性要求：k8s 探针不带 cookie。
	mux.HandleFunc("GET /api/healthz", s.handleHealthz)

	// 无需鉴权，且**不受** public.enabled 约束。
	//
	// 这三个端点必须恒可达：healthz 被挡会让 k8s 探针判 Pod 不健康而反复
	// 重启（一个本该只影响对外展示的开关变成服务不可用）；login/session
	// 被挡会把管理员锁在门外，没有任何方式把开关改回来。
	mux.HandleFunc("POST /api/login", auth.Login)
	mux.HandleFunc("POST /api/logout", auth.Logout)
	mux.HandleFunc("GET /api/session", s.handleSession)

	// 公开读端点：内容按角色脱敏，整体受 public.enabled 约束。
	//
	// 可用性看板与探针序列同为双角色：可用率是对外的信任背书，
	// 内部细节（错因、状态码、上游协议）由 SanitizeProbe 挡住。
	mux.Handle("GET /api/config", s.publicGate(http.HandlerFunc(s.handleConfig)))
	mux.Handle("GET /api/overview", s.publicGate(http.HandlerFunc(s.handleOverview)))
	mux.Handle("GET /api/quality/trend", s.publicGate(http.HandlerFunc(s.handleQualityTrend)))
	mux.Handle("GET /api/detail", s.publicGate(http.HandlerFunc(s.handleDetail)))
	mux.Handle("GET /api/runs", s.publicGate(http.HandlerFunc(s.handleRuns)))
	mux.Handle("GET /api/availability", s.publicGate(http.HandlerFunc(s.handleAvailability)))
	mux.Handle("GET /api/availability/probes", s.publicGate(http.HandlerFunc(s.handleAvailabilityProbes)))
	// 人工实测截图。内容按角色脱敏，且 handler 内对非管理员另有两道
	// 可见性闸门（条目开关 + 分组可见性），见 handleManualTestImage。
	mux.Handle("GET /api/manual-tests/image", s.publicGate(http.HandlerFunc(s.handleManualTestImage)))

	// 仅管理员
	mux.Handle("GET /api/history", auth.RequireAdmin(http.HandlerFunc(s.handleHistory)))
	mux.Handle("GET /api/runs/{id}/raw", auth.RequireAdmin(http.HandlerFunc(s.handleRunRaw)))
	mux.Handle("POST /api/probe", auth.RequireAdmin(http.HandlerFunc(s.handleProbe)))
	mux.Handle("GET /api/probe-all", auth.RequireAdmin(http.HandlerFunc(s.handleBatchStatus)))
	mux.Handle("POST /api/probe-all", auth.RequireAdmin(http.HandlerFunc(s.handleProbeAll)))
	// 人工实测总览，供 Settings 表格使用。GET 也要鉴权：它下发孤儿条目与
	// 文件缺失标记，对公开面没有用处，只会多暴露一层内部状态。
	mux.Handle("GET /api/manual-tests", auth.RequireAdmin(http.HandlerFunc(s.handleManualTests)))
	// 人工实测写路径。POST 同时承担创建与更新（省略 image 即只改文本与开关），
	// 故 Settings 里拨开关也走它，不另开 PATCH。
	mux.Handle("POST /api/manual-tests", auth.RequireAdmin(http.HandlerFunc(s.handleManualTestSave)))
	mux.Handle("DELETE /api/manual-tests", auth.RequireAdmin(http.HandlerFunc(s.handleManualTestDelete)))
	mux.Handle("POST /api/availability/probe", auth.RequireAdmin(http.HandlerFunc(s.handleAvailabilityProbe)))
	mux.Handle("POST /api/availability/probe-all", auth.RequireAdmin(http.HandlerFunc(s.handleAvailabilityProbeAll)))
	// 清除一个分组的探针历史与状态。不可逆，前端须二次确认。
	mux.Handle("POST /api/availability/group-purge", auth.RequireAdmin(http.HandlerFunc(s.handleAvailabilityGroupPurge)))
	// 配置页读写。GET 也要鉴权：它回传档位节奏、模型清单与变更历史，
	// 而这些对公开面没有用处，只会多暴露一层内部结构。
	// 模型候选清单。配置页专用，拿档位 sk 从目标站换来，不进公开面。
	mux.Handle("GET /api/model-catalog", auth.RequireAdmin(http.HandlerFunc(s.handleModelCatalog)))
	mux.Handle("GET /api/settings", auth.RequireAdmin(http.HandlerFunc(s.handleGetSettings)))
	mux.Handle("POST /api/settings", auth.RequireAdmin(http.HandlerFunc(s.handleSaveSettings)))

	// 未注册的 /api/* 一律 404，不要落到 SPA fallback 去——
	// 否则前端拿到一份 HTML 当 JSON 解析，错误信息会毫无头绪。
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSONError(w, http.StatusNotFound, "接口不存在")
	})

	return mux
}

// publicGate 在 public.enabled 为 false 时对非管理员回 404。
//
// # 为什么这个开关此前是死的
//
// public.enabled 一直存在于 probe.yaml、覆盖项与配置视图里，配置页上能改，
// 但没有任何端点检查它——关掉什么都不会发生。新增两个免鉴权的可用性端点
// 之后，这种错位变得不可接受：运维的心智是"关掉就不对外了"，而实际行为
// 是照样全部可读。
//
// 只补可用性侧会更糟：同一个开关在质量页与可用性页上行为不一致，比两边
// 都不生效更难排查。故一并补上——这是本次改动唯一触及质量侧既有行为的
// 地方。
//
// # 为什么 404 而非 403
//
// 403 等于确认"这里有东西，但不给你看"，而关掉公开页的意图是让它整个
// 不存在。404 不泄漏端点的存在。
//
// # 每次请求现取
//
// 开关可在配置页改，构造时读死会让改完要重启。读一次快照是一次原子
// 指针读，代价可忽略。
func (s *Server) publicGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.cfg().Public.Enabled && !s.auth.IsAdmin(r) {
			writeJSONError(w, http.StatusNotFound, "接口不存在")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// NewServerWithStatic 在 API 之外挂载前端静态资源。
//
// 与 NewServer 分开是为了让端点测试不依赖前端构建产物：
// 测试用 NewServer，生产用这个。
func NewServerWithStatic(live *settings.Live, st *store.Store, trigger Trigger,
	availTrigger AvailTrigger, cat Catalog, auth *Auth,
	images *manualimg.Store, logger *slog.Logger, static http.Handler) http.Handler {
	api := NewServer(live, st, trigger, availTrigger, cat, auth, images, logger)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.Path) >= 4 && r.URL.Path[:4] == "/api" {
			api.ServeHTTP(w, r)
			return
		}
		static.ServeHTTP(w, r)
	})
}
