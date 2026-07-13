package logdegrade

import (
	"context"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// scanIntervalFromEnv 读 OPS_LOGDEGRADE_SCAN_SEC（秒），默认 30s，非法或缺省回落默认。
func scanIntervalFromEnv() time.Duration {
	const def = 30 * time.Second
	v := os.Getenv("OPS_LOGDEGRADE_SCAN_SEC")
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return def
	}
	return time.Duration(n) * time.Second
}

// Feature 实现 shell.Feature，日志降级有状态模块挂到 /f/logdegrade/。
type Feature struct {
	jobList []jobs.Job
}

// NewFeature 构造 logdegrade feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string           { return "logdegrade" }
func (f *Feature) Title() string        { return "日志降级" }
func (f *Feature) Migrations() []string { return Migrations() }

// Mount 拿本地库 + 默认站上游，挂 API + UI + 扫描任务。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	db := deps.LocalDB(NS)
	if db == nil {
		if deps.Logger != nil {
			deps.Logger.Error("logdegrade: local db unavailable, feature degraded")
		}
		r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "logdegrade local db unavailable", http.StatusServiceUnavailable)
		})
		return
	}
	store := NewStore(db)

	// dry-run fetch 适配器：handler 用默认站拉错误日志。
	var dryRun fetchFunc
	if deps.Upstream != nil && deps.Stations != nil {
		defUp := deps.Upstream(deps.Stations.Default().ID)
		if defUp != nil {
			dryRun = func(ctx context.Context, cutoff, channelID int64) ([]ErrorLog, error) {
				return FetchErrorLogs(ctx, defUp, cutoff, channelID)
			}
		}
	}
	h := NewHandler(store, dryRun, nil)

	r.Handle(http.MethodGet, "/api/rules", h.ListRules)
	r.Handle(http.MethodPost, "/api/rules", h.CreateRule)
	r.Handle(http.MethodPut, "/api/rules/{id}", h.UpdateRule)
	r.Handle(http.MethodDelete, "/api/rules/{id}", h.DeleteRule)
	r.Handle(http.MethodGet, "/api/events", h.ListEvents)
	r.Handle(http.MethodPost, "/api/explain", h.Explain)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})

	// 扫描任务仅在注入了上游工厂与站点注册表时才启用（无站点无从拉日志/统计）。
	if deps.Upstream != nil && deps.Stations != nil {
		job := &DegradeJob{store: store, upFactory: deps.Upstream, stations: deps.Stations,
			notify: deps.Notify, logger: deps.Logger}
		interval := scanIntervalFromEnv()
		f.jobList = []jobs.Job{
			{Name: "logdegrade.scan", Interval: interval, Run: func(ctx context.Context) error { return job.runOnce(ctx) }},
		}
	}
}

// Jobs 返回扫描任务（Mount 后调用）。
func (f *Feature) Jobs() []jobs.Job { return f.jobList }
