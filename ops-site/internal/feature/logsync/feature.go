package logsync

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// syncIntervalFromEnv 读 OPS_LOGSYNC_INTERVAL_SEC（秒），默认 60s，非法或缺省回落默认。
func syncIntervalFromEnv() time.Duration {
	const def = 60 * time.Second
	v := os.Getenv("OPS_LOGSYNC_INTERVAL_SEC")
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return def
	}
	return time.Duration(n) * time.Second
}

// Feature 实现 shell.Feature，日志同步有状态模块挂到 /f/logsync/。
type Feature struct {
	jobList []jobs.Job
}

// NewFeature 构造 logsync feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string           { return "logsync" }
func (f *Feature) Title() string        { return "日志同步" }
func (f *Feature) Migrations() []string { return Migrations() }

// Mount 拿本地库挂 API，并在有站点注册表时启用同步任务。
//
// 页面已迁移为 SPA 原生页（web/src/features/logsync），旧地址重定向到外壳，
// 与本地库是否可用无关，接口错误由页面展示。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	r.Handle(http.MethodGet, "/", shell.RedirectToApp)

	var db *sql.DB
	if deps.LocalDB != nil {
		db = deps.LocalDB(NS)
	}
	if db == nil {
		if deps.Logger != nil {
			deps.Logger.Error("logsync: local db unavailable, feature degraded")
		}
		// 接口不注册时请求会落进上面的页面重定向，页面拿到的是外壳 HTML；
		// 单独给 /api/ 回 503 与原因，页面错误横幅才看得懂。
		r.Handle(http.MethodGet, "/api/", func(w http.ResponseWriter, _ *http.Request) {
			writeErr(w, http.StatusServiceUnavailable, errors.New("logsync local db unavailable"))
		})
		return
	}
	store := NewStore(db)

	// 同步任务仅在注入了上游工厂与站点注册表时可用（无站点则无从拉取与投递）。
	var job *SyncJob
	if deps.Upstream != nil && deps.Stations != nil {
		job = NewSyncJob(store, deps.Upstream, deps.Stations, deps.Logger)
		f.jobList = []jobs.Job{{
			Name:     "logsync.sync",
			Interval: syncIntervalFromEnv(),
			Run:      func(ctx context.Context) error { return job.runOnce(ctx) },
		}}
	}
	h := NewHandler(store, deps.Stations, job)

	r.Handle(http.MethodGet, "/api/stations", h.Stations)
	r.Handle(http.MethodGet, "/api/rules", h.ListRules)
	r.Handle(http.MethodPost, "/api/rules", h.CreateRule)
	r.Handle(http.MethodPut, "/api/rules/{id}", h.UpdateRule)
	r.Handle(http.MethodDelete, "/api/rules/{id}", h.DeleteRule)
	r.Handle(http.MethodPost, "/api/rules/{id}/toggle", h.ToggleRule)
	r.Handle(http.MethodPost, "/api/rules/{id}/reset", h.ResetCursor)
	r.Handle(http.MethodPost, "/api/rules/{id}/run", h.RunRule)
}

// Jobs 返回同步任务（Mount 后调用）。
func (f *Feature) Jobs() []jobs.Job { return f.jobList }
