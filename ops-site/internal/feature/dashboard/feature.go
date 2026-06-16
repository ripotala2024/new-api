package dashboard

import (
	"context"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

const (
	aggInterval   = 5 * time.Minute // 聚合频率
	defaultWindow = 10800           // 错误统计窗口(秒) = 3h，与 channel 页默认一致
	retainSec     = 7 * 24 * 3600   // 快照保留 7 天
)

// Feature 实现 shell.Feature，渠道健康总览有状态模块挂到 /f/dashboard/。
type Feature struct {
	jobList []jobs.Job
}

// NewFeature 构造 dashboard feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string           { return "dashboard" }
func (f *Feature) Title() string        { return "渠道健康总览" }
func (f *Feature) Migrations() []string { return Migrations() }

// Mount 拿本地库 + 默认站上游，挂 API + UI + 聚合任务。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	db := deps.LocalDB(NS)
	if db == nil {
		if deps.Logger != nil {
			deps.Logger.Error("dashboard: local db unavailable, feature degraded")
		}
		r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "dashboard local db unavailable", http.StatusServiceUnavailable)
		})
		return
	}
	store := NewStore(db)

	var up upstream.Upstream
	if deps.Stations != nil && deps.Upstream != nil {
		up = deps.Upstream(deps.Stations.Default().ID)
	}
	h := NewHandler(store, up, defaultWindow, nil)
	if deps.Upstream != nil && deps.Stations != nil {
		h.WithStations(deps.Upstream, deps.Stations.Default().ID)
	}

	r.Handle(http.MethodGet, "/api/current", h.Current)
	r.Handle(http.MethodGet, "/api/latest", h.Latest)
	r.Handle(http.MethodGet, "/api/trend", h.Trend)
	// v2 多维分析（避开旧 /api/trend）
	r.Handle(http.MethodGet, "/api/kpi", h.KPIHandler)
	r.Handle(http.MethodGet, "/api/rank", h.RankHandler)
	r.Handle(http.MethodGet, "/api/series", h.SeriesHandler)
	r.Handle(http.MethodGet, "/api/users", h.UsersHandler)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})

	// 聚合任务仅在有上游时注册。
	if up != nil {
		job := &AggJob{store: store, up: up, windowSec: defaultWindow, retainSec: retainSec, logger: deps.Logger}
		f.jobList = []jobs.Job{
			{Name: "dashboard.aggregate", Interval: aggInterval, Run: func(ctx context.Context) error { return job.runOnce(ctx) }},
		}
	}
}

// Jobs 返回聚合任务（Mount 后调用）。
func (f *Feature) Jobs() []jobs.Job { return f.jobList }
