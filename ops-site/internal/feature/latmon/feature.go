package latmon

import (
	"context"
	"embed"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

//go:embed ui/index.html
var indexHTML []byte

// uiFS 内嵌功能页静态资源（app.js / latmon.css）。页面 JS 单独成文件，
// 避免 index.html 过长。
//
//go:embed ui/*
var uiFS embed.FS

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

// Mount 拿本地库挂 API + UI，并在有站点注册表时启用判定任务。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	db := deps.LocalDB(NS)
	if db == nil {
		if deps.Logger != nil {
			deps.Logger.Error("latmon: local db unavailable, feature degraded")
		}
		r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "latmon local db unavailable", http.StatusServiceUnavailable)
		})
		return
	}
	store := NewStore(db)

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
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
	// index.html 里硬编码引用 /f/latmon/ui/app.js，StripPrefix 前缀必须与之一致，
	// 否则整页 JS 404 失效（由 mount_test 兜底）。
	if uiSub, err := fs.Sub(uiFS, "ui"); err == nil {
		r.Handle(http.MethodGet, "/ui/", func(w http.ResponseWriter, req *http.Request) {
			http.StripPrefix("/f/latmon/ui/", http.FileServer(http.FS(uiSub))).ServeHTTP(w, req)
		})
	}
}

// Jobs 返回判定任务（Mount 后调用）。
func (f *Feature) Jobs() []jobs.Job { return f.jobList }
