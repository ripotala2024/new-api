package errmon

import (
	"context"
	"embed"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

//go:embed ui/index.html
var indexHTML []byte

//go:embed ui/detail.html
var detailHTML []byte

// uiFS 内嵌功能页静态资源（app.js）。页面 JS 单独成文件，避免 index.html 过长。
//
//go:embed ui/*
var uiFS embed.FS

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

// Mount 拿本地库挂 API + UI，并在有站点注册表时启用拉取任务。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	db := deps.LocalDB(NS)
	if db == nil {
		if deps.Logger != nil {
			deps.Logger.Error("errmon: local db unavailable, feature degraded")
		}
		r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "errmon local db unavailable", http.StatusServiceUnavailable)
		})
		return
	}
	store := NewStore(db)

	// 拉取任务仅在注入了上游工厂与站点注册表时可用（无站点无从拉日志）。
	var job *PollJob
	if deps.Upstream != nil && deps.Stations != nil {
		job = NewPollJob(store, deps.Upstream, deps.Stations, deps.ErrmonNotify, baseURLFromEnv(), deps.Logger)
		f.jobList = []jobs.Job{{
			Name:     "errmon.poll",
			Interval: pollIntervalFromEnv(),
			Run:      func(ctx context.Context) error { return job.runOnce(ctx) },
		}}
	}
	h := NewHandler(store, deps.Stations)
	// 手动回溯仅在拉取任务可用（有上游 + 站点注册表）时接线，否则接口返回 503。
	if job != nil {
		h = h.WithBackfill(job.Backfill)
	}
	if deps.Upstream != nil {
		h = h.WithUpstream(deps.Upstream)
	}

	r.Handle(http.MethodGet, "/api/stations", h.Stations)
	// 计费展示配置：详情抽屉把额度换算成人民币用。
	r.Handle(http.MethodGet, "/api/currency", h.Currency)
	r.Handle(http.MethodGet, "/api/overview", h.Overview)
	// 告警配置（再次告警阈值）：页面「通知设置」弹窗读写。
	r.Handle(http.MethodGet, "/api/config", h.GetConfig)
	r.Handle(http.MethodPut, "/api/config", h.SaveConfig)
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
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
	// 详情二级页面：/f/errmon/detail?event=<id>，独立页而非抽屉，
	// 承载四视角 Tab 与处理记录，可直接分享 URL。
	r.Handle(http.MethodGet, "/detail", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(detailHTML)
	})
	// index.html 里硬编码引用 /f/errmon/ui/app.js，StripPrefix 前缀必须与之一致，
	// 否则整页 JS 404 失效（由 mount_test 兜底）。
	if uiSub, err := fs.Sub(uiFS, "ui"); err == nil {
		r.Handle(http.MethodGet, "/ui/", func(w http.ResponseWriter, req *http.Request) {
			http.StripPrefix("/f/errmon/ui/", http.FileServer(http.FS(uiSub))).ServeHTTP(w, req)
		})
	}
}

// Jobs 返回拉取任务（Mount 后调用）。
func (f *Feature) Jobs() []jobs.Job { return f.jobList }
