package logsync

import (
	"context"
	"embed"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

//go:embed ui/index.html
var indexHTML []byte

// uiFS 内嵌功能页静态资源（app.js / logsync.css）。
// 页面 JS 与样式单独成文件，避免 index.html 过长。
//
//go:embed ui/*
var uiFS embed.FS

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

// Mount 拿本地库挂 API + UI，并在有站点注册表时启用同步任务。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	db := deps.LocalDB(NS)
	if db == nil {
		if deps.Logger != nil {
			deps.Logger.Error("logsync: local db unavailable, feature degraded")
		}
		r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "logsync local db unavailable", http.StatusServiceUnavailable)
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
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
	// index.html 里硬编码引用 /f/logsync/ui/app.js 与 logsync.css，
	// StripPrefix 前缀必须与之一致，否则整页 JS/CSS 404 失效（由 mount_test 兜底）。
	if uiSub, err := fs.Sub(uiFS, "ui"); err == nil {
		r.Handle(http.MethodGet, "/ui/", func(w http.ResponseWriter, req *http.Request) {
			http.StripPrefix("/f/logsync/ui/", http.FileServer(http.FS(uiSub))).ServeHTTP(w, req)
		})
	}
}

// Jobs 返回同步任务（Mount 后调用）。
func (f *Feature) Jobs() []jobs.Job { return f.jobList }
