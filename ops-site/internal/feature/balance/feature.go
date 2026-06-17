package balance

import (
	"context"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

const (
	pollInterval  = 5 * time.Minute
	dailyInterval = 1 * time.Hour
)

// Feature 实现 shell.Feature，余额监控有状态模块挂到 /f/balance/。
type Feature struct {
	jobList []jobs.Job
}

// NewFeature 构造 balance feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "balance" }
func (f *Feature) Title() string { return "余额监控" }

// Migrations 返回三表 DDL（外壳 LocalDB(NS) 首开时执行）。NS != ID，故在 serve.go 显式登记。
func (f *Feature) Migrations() []string { return Migrations() }

// Mount 拿本地库构造 store/handler/jobs，挂 API + UI。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	db := deps.LocalDB(NS)
	if db == nil {
		if deps.Logger != nil {
			deps.Logger.Error("balance: local db unavailable, feature degraded")
		}
		r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "balance local db unavailable", http.StatusServiceUnavailable)
		})
		return
	}
	store := NewStore(db)
	if err := ensureColumns(db); err != nil {
		if deps.Logger != nil {
			deps.Logger.Error("balance: ensureColumns failed", "err", err)
		}
	}
	h := NewHandler(store, QueryBalance)

	r.Handle(http.MethodGet, "/api/targets", h.List)
	r.Handle(http.MethodPost, "/api/targets", h.Create)
	r.Handle(http.MethodPut, "/api/targets/{id}", h.Update)
	r.Handle(http.MethodDelete, "/api/targets/{id}", h.Delete)
	r.Handle(http.MethodGet, "/api/targets/{id}/trend", h.Trend)
	r.Handle(http.MethodPost, "/api/test-connection", h.TestConn)
	r.Handle(http.MethodGet, "/api/import/template", h.ImportTemplate)
	r.Handle(http.MethodPost, "/api/import/preview", h.ImportPreview)
	r.Handle(http.MethodPost, "/api/import/commit", h.ImportCommit)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})

	poll := &PollJob{store: store, notify: deps.Notify, queryFn: QueryBalance, logger: deps.Logger}
	h.withPoll(poll)
	daily := &DailyJob{store: store, logger: deps.Logger}
	f.jobList = []jobs.Job{
		{Name: "balance.poll", Interval: pollInterval, Run: func(ctx context.Context) error { return poll.runOnce(ctx) }},
		{Name: "balance.daily", Interval: dailyInterval, Run: func(ctx context.Context) error { return daily.runOnce(ctx) }},
	}
}

// Jobs 返回采集 + 日聚合任务（Mount 后调用，对照 server.go 顺序）。
func (f *Feature) Jobs() []jobs.Job { return f.jobList }
