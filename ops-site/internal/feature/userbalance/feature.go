package userbalance

import (
	"context"
	"database/sql"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// defaultPollInterval 是采集间隔缺省值。跨站全量拉取有成本，默认放到 5 分钟；
// 用户量极大的部署可用 OPS_USERBALANCE_POLL_SEC 调长。
const defaultPollInterval = 5 * time.Minute

// Feature 实现 shell.Feature，用户余额监控挂到 /f/userbalance/。
type Feature struct {
	jobList []jobs.Job
}

// NewFeature 构造 userbalance feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string           { return "userbalance" }
func (f *Feature) Title() string        { return "用户余额监控" }
func (f *Feature) Migrations() []string { return Migrations() }
func (f *Feature) Jobs() []jobs.Job     { return f.jobList }

// Mount 挂看板/配置/名单 API + 内嵌 UI，并装配采集 job。
// 本地库或站点注册表缺失时降级为只读不可用态（回 503），不 panic。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	f.mountUI(r)

	// LocalDB 本身可能为 nil（外壳未注入，如仅挂路由的测试场景），须先判函数再调用。
	var db *sql.DB
	if deps.LocalDB != nil {
		db = deps.LocalDB(NS)
	}
	if db == nil || deps.Stations == nil || deps.Upstream == nil {
		if deps.Logger != nil {
			deps.Logger.Error("userbalance: 依赖缺失，功能降级为不可用",
				"db", db != nil, "stations", deps.Stations != nil, "upstream", deps.Upstream != nil)
		}
		r.Handle(http.MethodGet, "/api/overview", unavailable)
		r.Handle(http.MethodGet, "/api/stations", unavailable)
		r.Handle(http.MethodGet, "/api/watches", unavailable)
		return
	}

	store := NewStore(db)
	c := newCollector(deps.Upstream)
	gate := newAlertGate(store, deps.Logger)
	h := NewHandler(store, deps.Stations, c, gate)

	r.Handle(http.MethodGet, "/api/overview", h.Overview)
	r.Handle(http.MethodGet, "/api/stations", h.Stations)
	r.Handle(http.MethodPut, "/api/config", h.UpsertConfig)
	r.Handle(http.MethodGet, "/api/watches", h.ListWatches)
	r.Handle(http.MethodPost, "/api/watches", h.CreateWatch)
	r.Handle(http.MethodPut, "/api/watches/{id}", h.UpdateWatch)
	r.Handle(http.MethodDelete, "/api/watches/{id}", h.DeleteWatch)
	r.Handle(http.MethodPost, "/api/ack/{id}", h.AckWatch)

	job := &PollJob{store: store, stations: deps.Stations, collect: c,
		notify: deps.Notify, gate: gate, logger: deps.Logger}
	f.jobList = []jobs.Job{{
		Name:     "userbalance.poll",
		Interval: pollIntervalFromEnv(),
		Run:      func(ctx context.Context) error { return job.runOnce(ctx) },
	}}
}

// mountUI 挂内嵌页 + 静态资源；与 API 是否可用无关，始终挂载（页内自行展示错误）。
func (f *Feature) mountUI(r shell.Router) {
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
	if uiSub, err := fs.Sub(uiFS, "ui"); err == nil {
		r.Handle(http.MethodGet, "/ui/", func(w http.ResponseWriter, req *http.Request) {
			http.StripPrefix("/f/userbalance/ui/", http.FileServer(http.FS(uiSub))).ServeHTTP(w, req)
		})
	}
}

// pollIntervalFromEnv 读 OPS_USERBALANCE_POLL_SEC（秒），非法或缺省回落 defaultPollInterval。
func pollIntervalFromEnv() time.Duration {
	v := os.Getenv("OPS_USERBALANCE_POLL_SEC")
	if v == "" {
		return defaultPollInterval
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return defaultPollInterval
	}
	return time.Duration(n) * time.Second
}

func unavailable(w http.ResponseWriter, _ *http.Request) {
	writeErr(w, http.StatusServiceUnavailable, "userbalance 本地库或站点注册表不可用")
}
