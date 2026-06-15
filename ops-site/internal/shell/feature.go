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

// Deps 注入横切能力。station 是请求级参数，不是模块级。
// 功能模块不持有 SK、不持有 station 列表，全部经 Deps 按需取。
type Deps struct {
	Stations *station.Registry                        // 按 id 取 {base_url, sk, uid}
	Upstream func(stationID string) upstream.Upstream // 按 station 取上游客户端
	LocalDB  func(ns string) *sql.DB                  // 按功能命名空间取本地 SQLite
	Notify   notify.DingTalk                          // 钉钉 webhook 共享组件
	Logger   *slog.Logger
}

// Router 抽象包一层 *http.ServeMux，便于前缀挂载与测试。
type Router interface {
	Handle(method, pattern string, h http.HandlerFunc)
}
