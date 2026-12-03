// Package shell 定义 ops 外壳与功能模块之间的契约接口。
package shell

import (
	"database/sql"
	"log/slog"
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// Feature 是每个功能模块对外暴露的唯一接口，外壳按 OPS_FEATURES 开关挂载。
type Feature interface {
	ID() string                // "channel"，路由前缀 /f/channel/
	Title() string             // 侧栏导航名
	Mount(r Router, deps Deps) // 挂 API + 内嵌 UI
	Jobs() []jobs.Job          // 可选：interval-only 后台任务（薄客户端返回 nil）
	Migrations() []string      // 可选：本地表 DDL（薄客户端返回 nil）
}

// RootMounter 是 Feature 的可选扩展：需要在站点根路径挂路由的功能实现它。
// 仅用于第三方运行时硬编码根路径资源的场景（如 Next.js/turbopack 硬编码 /_next/），
// 常规功能路由一律走 /f/<id>/ 前缀，禁止借此接口挂业务路由。
type RootMounter interface {
	MountRoot(r Router, deps Deps)
}

// Deps 注入横切能力。station 是请求级参数，不是模块级。
// 功能模块不持有 SK、不持有 station 列表，全部经 Deps 按需取。
type Deps struct {
	Stations           *station.Registry                        // 按 id 取 {base_url, sk, uid}
	Upstream           func(stationID string) upstream.Upstream // 按 station 取上游客户端
	TraceUpstream      func(stationID string) upstream.Upstream // 仅 trace：按站选择分析站或原站，已配置分析站禁止回退
	LocalDB            func(ns string) *sql.DB                  // 按功能命名空间取本地 SQLite
	Notify             notify.DingTalk                          // 钉钉 webhook 共享组件
	BillingAlertNotify notify.DingTalk                          // 扣费异常预警专用，未配置时为 nil
	ErrmonNotify       notify.DingTalk                          // 报错监控专用，未配置时为 nil
	Logger             *slog.Logger
	Actor              func(*http.Request) string // 从已验证会话提取操作人
	// Audit 写细粒度审计日志（含 detail JSON）。featureID 为当前功能模块 ID，
	// detail 为操作详情 JSON 字符串（如额度调整的金额、前后余额等），
	// r 用于提取当前登录用户、请求路径、station 参数等上下文。
	// 功能模块调用前必须判空（Audit 可能为 nil）。
	Audit func(featureID, detail string, r *http.Request)
	// HasPerm 可选：校验当前请求用户是否拥有指定细粒度权限（requiredLevel 为 "read" 或 "write"）。
	// 为 nil 时（未启用 RBAC 或单测）视为放行。
	HasPerm          func(r *http.Request, permID, requiredLevel string) bool
	RPACDPURL        string // RPA 余额抓取的 CDP 端点（HTTP 基址）
	RPABookmarksPath string // Chromium 书签文件路径，空则跳过收藏夹查找
}

// Router 抽象包一层 *http.ServeMux，便于前缀挂载与测试。
type Router interface {
	Handle(method, pattern string, h http.HandlerFunc)
}
