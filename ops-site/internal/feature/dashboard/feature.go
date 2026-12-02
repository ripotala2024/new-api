package dashboard

import (
	"context"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

const (
	aggInterval   = 5 * time.Minute // 聚合频率
	defaultWindow = 10800           // 错误统计窗口(秒) = 3h，与 channel 页默认一致
	retainSec     = 7 * 24 * 3600   // 健康快照保留 7 天

	rollupInterval                = 24 * time.Hour // 天级滚动频率
	snapshot5minRetainDaysDefault = 14             // 5min 表保留天数
	dailyRetainDaysDefault        = 180            // 天表保留天数
)

// envInt 读环境变量整数，缺失或非法回退 def。
func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

// Feature 实现 shell.Feature，渠道健康总览有状态模块挂到 /f/dashboard/。
type Feature struct {
	jobList []jobs.Job
}

// NewFeature 构造 dashboard feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string           { return "dashboard" }
func (f *Feature) Title() string        { return "渠道健康" }
func (f *Feature) Migrations() []string { return Migrations() }

// Mount 拿本地库 + 默认站上游，挂 API + 聚合任务。
// 页面已迁移为 SPA 原生页（web/src/features/dashboard），旧地址 /f/dashboard/ 重定向到外壳。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	db := deps.LocalDB(NS)
	if db == nil {
		if deps.Logger != nil {
			deps.Logger.Error("dashboard: local db unavailable, feature degraded")
		}
		// 迁移前 "/" 兜底同时覆盖了 /api/*；页面改为重定向后，接口仍保持原来的 503 纯文本，
		// 原生页据此显示错误，而不是被重定向拿到 SPA 的 HTML。
		r.Handle(http.MethodGet, "/api/", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "dashboard local db unavailable", http.StatusServiceUnavailable)
		})
		r.Handle(http.MethodGet, "/", shell.RedirectToApp)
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
	r.Handle(http.MethodGet, "/", shell.RedirectToApp)

	// 聚合任务仅在有上游时注册。
	if up != nil {
		job := &AggJob{store: store, up: up, windowSec: defaultWindow, retainSec: retainSec, logger: deps.Logger}
		rollup := &RollupJob{
			store:          store,
			retain5minSec:  int64(envInt("OPS_CHQUALITY_SNAPSHOT_5MIN_DAYS", snapshot5minRetainDaysDefault)) * 86400,
			retainDailySec: int64(envInt("OPS_CHQUALITY_DAILY_DAYS", dailyRetainDaysDefault)) * 86400,
			logger:         deps.Logger,
		}
		f.jobList = []jobs.Job{
			{Name: "dashboard.aggregate", Interval: aggInterval, Run: func(ctx context.Context) error { return job.runOnce(ctx) }},
			{Name: "dashboard.rollup_daily", Interval: rollupInterval, Run: func(ctx context.Context) error { return rollup.runOnce(ctx) }},
		}
	}
}

// Jobs 返回聚合任务（Mount 后调用）。
func (f *Feature) Jobs() []jobs.Job { return f.jobList }
