package errmon

import (
	"context"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// pollIntervalFromEnv 读 OPS_ERRMON_POLL_SEC（秒），默认 60s，非法或缺省回落默认。
func pollIntervalFromEnv() time.Duration {
	const def = 60 * time.Second
	v := os.Getenv("OPS_ERRMON_POLL_SEC")
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return def
	}
	return time.Duration(n) * time.Second
}

// baseURLFromEnv 读 OPS_SITE_BASE_URL，用于拼钉钉告警里的「快速处理」链接。
// 未配置时返回空串，告警照发但链接退化为相对路径（钉钉里不可点，只作提示）。
func baseURLFromEnv() string {
	return strings.TrimRight(os.Getenv("OPS_SITE_BASE_URL"), "/")
}

// Feature 实现 shell.Feature，报错监控有状态模块挂到 /f/errmon/。
type Feature struct {
	jobList []jobs.Job
}

// NewFeature 构造 errmon feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string           { return "errmon" }
func (f *Feature) Title() string        { return "报错监控" }
func (f *Feature) Migrations() []string { return Migrations() }

// Mount 拿本地库挂 API，并在有站点注册表时启用拉取任务。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	// 列表页与事件详情已迁移为 SPA 原生页（web/src/features/errmon），旧地址与钉钉告警里的
	// /f/errmon/detail?event=<id> 重定向到外壳并保留查询串。与本地库是否可用无关，始终挂载，
	// 接口错误由页面展示。
	r.Handle(http.MethodGet, "/", shell.RedirectToApp)
	r.Handle(http.MethodGet, "/detail", shell.RedirectToApp)

	db := deps.LocalDB(NS)
	if db == nil {
		if deps.Logger != nil {
			deps.Logger.Error("errmon: local db unavailable, feature degraded")
		}
		r.Handle(http.MethodGet, "/api/", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "errmon local db unavailable", http.StatusServiceUnavailable)
		})
		return
	}
	store := NewStore(db)
	f.jobList = nil

	// 拉取任务仅在注入了上游工厂与站点注册表时可用（无站点无从拉日志）。
	var job *PollJob
	if deps.Upstream != nil && deps.Stations != nil {
		// 新部署统一使用 OPS_DINGTALK_WEBHOOK；保留 ErrmonNotify 作为兼容期的
		// 专用通道，已配置时优先使用，未配置则回落到共享通知器。
		notifier := deps.ErrmonNotify
		if notifier == nil {
			notifier = deps.Notify
		}
		job = NewPollJob(store, deps.Upstream, deps.Stations, notifier, baseURLFromEnv(), deps.Logger)
		f.jobList = []jobs.Job{{
			Name:     "errmon.poll",
			Interval: pollIntervalFromEnv(),
			Run:      func(ctx context.Context) error { return job.runOnce(ctx) },
		}}
	}
	// 只依赖本地库；无站点或禁用拉取也必须清理历史数据。
	f.jobList = append(f.jobList, jobs.Job{
		Name:     "errmon.retention",
		Interval: time.Hour,
		Run:      func(ctx context.Context) error { return store.PurgeExpired(ctx, time.Now().Unix()) },
	})
	h := NewHandler(store, deps.Stations)
	// 手动回溯仅在拉取任务可用（有上游 + 站点注册表）时接线，否则接口返回 503。
	if job != nil {
		h = h.WithBackfill(job.Backfill)
	}
	if deps.Upstream != nil {
		h = h.WithUpstream(deps.Upstream)
	}

	r.Handle(http.MethodGet, "/api/config", h.GetConfig)
	r.Handle(http.MethodPut, "/api/config", h.SaveConfig)
	r.Handle(http.MethodGet, "/api/stations", h.Stations)
	// 计费展示配置：详情抽屉把额度换算成人民币用。
	r.Handle(http.MethodGet, "/api/currency", h.Currency)
	r.Handle(http.MethodGet, "/api/overview", h.Overview)
	r.Handle(http.MethodGet, "/api/events", h.ListEvents)
	r.Handle(http.MethodGet, "/api/events/{id}", h.GetEvent)
	r.Handle(http.MethodGet, "/api/events/{id}/logs", h.ListEventLogs)
	// 单条日志明细：详情弹窗按需加载，避免为找一条而翻页拉全量。
	r.Handle(http.MethodGet, "/api/events/{id}/logs/{logID}", h.GetEventLog)
	r.Handle(http.MethodGet, "/api/events/{id}/users", h.ListEventUsers)
	r.Handle(http.MethodGet, "/api/events/{id}/calls", h.ListEventCalls)
	r.Handle(http.MethodGet, "/api/events/{id}/channels", h.ListEventChannels)
	r.Handle(http.MethodPost, "/api/events/{id}/handle", h.HandleEvent)
	r.Handle(http.MethodPost, "/api/events/{id}/reopen", h.ReopenEvent)
	// 手动回溯：联调与补数据用，不影响定时轮询的游标推进。
	r.Handle(http.MethodPost, "/api/backfill", h.Backfill)
}

// Jobs 返回拉取任务（Mount 后调用）。
func (f *Feature) Jobs() []jobs.Job { return f.jobList }
