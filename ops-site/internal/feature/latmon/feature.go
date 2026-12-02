package latmon

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// baseURLFromEnv 读 OPS_SITE_BASE_URL，用于拼钉钉告警里的「查看详情」链接。
// 未配置时返回空串，告警照发但链接退化为相对路径（钉钉里不可点，只作提示）。
func baseURLFromEnv() string {
	return strings.TrimRight(os.Getenv("OPS_SITE_BASE_URL"), "/")
}

// Feature 实现 shell.Feature，延迟预警有状态模块挂到 /f/latmon/。
type Feature struct {
	jobList []jobs.Job
}

// NewFeature 构造 latmon feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string           { return "latmon" }
func (f *Feature) Title() string        { return "延迟预警" }
func (f *Feature) Migrations() []string { return Migrations() }

// Mount 拿本地库挂 API，并在有站点注册表时启用判定任务。
//
// 页面已迁移为 SPA 原生页（web/src/features/latmon）：旧地址与钉钉告警链接
// （/f/latmon/?event=<id>）重定向到外壳，与本地库是否可用无关，页内自行展示接口错误。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	r.Handle(http.MethodGet, "/", shell.RedirectToApp)

	db := deps.LocalDB(NS)
	if db == nil {
		if deps.Logger != nil {
			deps.Logger.Error("latmon: local db unavailable, feature degraded")
		}
		// 接口不注册时请求会落进上面的页面重定向，页面拿到的是外壳 HTML；
		// 单独给 /api/ 回 503 与原因，页面错误横幅才看得懂。
		r.Handle(http.MethodGet, "/api/", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "latmon local db unavailable", http.StatusServiceUnavailable)
		})
		return
	}
	store := NewStore(db)
	f.jobList = nil

	// 判定任务仅在注入了上游工厂与站点注册表时可用（无站点无从拉日志）。
	//
	// Interval 用固定基准节拍而非配置里的 poll_sec：调度器的 Interval 在挂载时
	// 就定死了，而周期是页面可配的。真正的周期节流在 PollJob.Tick 里按配置做。
	if deps.Upstream != nil && deps.Stations != nil {
		job := NewPollJob(store, deps.Upstream, deps.Stations, deps.Notify,
			baseURLFromEnv(), deps.Logger)
		f.jobList = []jobs.Job{{
			Name:     "latmon.poll",
			Interval: TickSec * time.Second,
			Run:      func(ctx context.Context) error { return job.Tick(ctx) },
		}}
	}
	// 只依赖本地库；无站点或禁用拉取也必须清理历史数据。
	f.jobList = append(f.jobList, jobs.Job{
		Name:     "latmon.retention",
		Interval: time.Hour,
		Run:      func(ctx context.Context) error { return store.PurgeExpired(ctx, time.Now().Unix()) },
	})
	h := NewHandler(store, deps.Stations)

	r.Handle(http.MethodGet, "/api/stations", h.Stations)
	r.Handle(http.MethodGet, "/api/config", h.GetConfig)
	r.Handle(http.MethodPut, "/api/config", h.SaveConfig)
	r.Handle(http.MethodGet, "/api/overview", h.Overview)
	r.Handle(http.MethodGet, "/api/events", h.ListEvents)
	r.Handle(http.MethodGet, "/api/events/{id}", h.GetEvent)
	r.Handle(http.MethodGet, "/api/events/{id}/samples", h.ListEventSamples)
	r.Handle(http.MethodPost, "/api/events/{id}/handle", h.HandleEvent)
	r.Handle(http.MethodPost, "/api/events/{id}/reopen", h.ReopenEvent)
}

// Jobs 返回判定任务（Mount 后调用）。
func (f *Feature) Jobs() []jobs.Job { return f.jobList }
