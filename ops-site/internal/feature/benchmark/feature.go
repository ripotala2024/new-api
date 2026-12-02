// Package benchmark 是 ops-site 的 token 压测 Feature（移植自独立 benchmark 工具）。
//
// 铁律7例外：本 Feature 是 ops-site 中唯一依赖 relay 真实调用权限的功能。
// 它使用独立的 OPS_BENCH_SK（绝不入 stations.yaml，不复用 station SK），仅用于压测。
// 其余任何 Feature 严禁依赖 relay 权限。
package benchmark

import (
	"database/sql"
	"net/http"
	"os"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// Feature 实现 shell.Feature，Token 压测有状态模块挂到 /f/benchmark/。
type Feature struct {
	h       *Handler
	jobList []jobs.Job
}

// NewFeature 构造 benchmark feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "benchmark" }
func (f *Feature) Title() string { return "性能压测" }

// Mount 拿本地库 + OPS_BENCH_SK 构造 handler/runner/jobs，挂 API，并将旧首页重定向到 SPA 外壳。
//
// 页面已迁移为 SPA 原生页（web/src/features/benchmark）：旧地址重定向到外壳，
// 与本地库是否可用无关，接口错误由页面自行展示。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	r.Handle(http.MethodGet, "/", shell.RedirectToApp)

	sk := os.Getenv("OPS_BENCH_SK") // relay 例外 SK
	var db *sql.DB
	if deps.LocalDB != nil {
		db = deps.LocalDB(NS)
	}
	if db == nil {
		if deps.Logger != nil {
			deps.Logger.Error("benchmark: local db unavailable, feature degraded")
		}
		// 单独给 /api/ 回 503，避免接口请求落进上面的页面重定向拿到外壳 HTML。
		unavailable := func(w http.ResponseWriter, _ *http.Request) {
			writeErr(w, http.StatusServiceUnavailable, "benchmark local db unavailable")
		}
		r.Handle(http.MethodGet, "/api/", unavailable)
		r.Handle(http.MethodPost, "/api/", unavailable)
		r.Handle(http.MethodPut, "/api/", unavailable)
		r.Handle(http.MethodPatch, "/api/", unavailable)
		r.Handle(http.MethodDelete, "/api/", unavailable)
		return
	}

	f.h = newHandler(db, sk, deps.Logger)

	// 路由对齐原 benchmark server（去掉独立 /api 前缀，挂到 feature 前缀下）。
	r.Handle(http.MethodGet, "/api/config", f.h.GetConfig)
	r.Handle(http.MethodPut, "/api/config", f.h.SaveConfig)
	r.Handle(http.MethodPost, "/api/models", f.h.CreateModel)
	r.Handle(http.MethodPatch, "/api/models/{name}", f.h.PatchModel)
	r.Handle(http.MethodDelete, "/api/models/{name}", f.h.DeleteModel)
	r.Handle(http.MethodGet, "/api/groups", f.h.Groups)
	r.Handle(http.MethodPost, "/api/groups/start", f.h.StartGroup)
	r.Handle(http.MethodPost, "/api/groups/stop", f.h.StopGroup)
	r.Handle(http.MethodPost, "/api/groups/start-all", f.h.StartAll)
	r.Handle(http.MethodPost, "/api/groups/stop-all", f.h.StopAll)
	r.Handle(http.MethodGet, "/api/metrics", f.h.Metrics)
	r.Handle(http.MethodGet, "/api/timeseries", f.h.Timeseries)
	r.Handle(http.MethodGet, "/api/recent", f.h.Recent)

	// Jobs: 周期清理旧数据（interval-only, 铁律3）
	f.jobList = f.h.Jobs()
}

// Jobs 返回按天清理旧压测数据的周期任务（interval-only，移植自原 prune 逻辑）。
func (f *Feature) Jobs() []jobs.Job { return f.jobList }

// Migrations 返回建表 DDL（外壳 LocalDB(NS) 首开时执行）。
func (f *Feature) Migrations() []string { return Migrations() }
