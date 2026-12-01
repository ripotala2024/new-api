// Package datasource 是「数据源设置」功能模块：统一管理运营站点、关联站点、上游三类数据源配置。
package datasource

import (
	"context"
	"net/http"
	"os"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// NS 是本地存储命名空间（与 datasourcestore.NS 对齐，供 serve.go 登记迁移）。
const NS = datasourcestore.NS

// pollInterval/dailyInterval 迁自 balance.Feature，job 名 balance.poll/balance.daily 保留不变（对齐既有监控/日志）。
const (
	pollInterval  = 5 * time.Minute
	dailyInterval = 1 * time.Hour
)

// Feature 实现 shell.Feature，提供运营站点/关联站点/上游三类数据源配置 CRUD + UI。
// Task 4/5/6 已装配运营/关联/上游三部分 handler；Task 7 接入真正 QueryBalance provider 与采集/日聚合 job。
type Feature struct {
	jobList []jobs.Job
	// rootNext 是 /_next/* 根路由 handler（按 Referer 关联站点回源）；存储不可用时为 nil。
	rootNext http.HandlerFunc
}

// NewFeature 构造 datasource feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "datasource" }
func (f *Feature) Title() string { return "数据源设置" }

// Mount 装配运营站点/关联站点/上游站点 CRUD/test/SQL 执行/导入 API 与内嵌 UI。库或密钥缺失时降级为只读空态。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	var oh *operateHandler
	var lh *linkedHandler
	var ph *linkedProxyHandler
	var uh *upstreamHandler
	var mh *monitorHandler
	var msh *monitorSiteHandler
	db := deps.LocalDB(NS)
	secret := []byte(os.Getenv("OPS_SECRET_KEY"))
	if db != nil {
		store, err := datasourcestore.New(db, secret)
		if err != nil {
			if deps.Logger != nil {
				deps.Logger.Warn("datasource store init failed", "err", err)
			}
		} else {
			oh = newOperateHandler(store, deps.Stations, &http.Client{Timeout: 15 * time.Second})
			lh = newLinkedHandler(store)
			ph = newLinkedProxyHandler(store, deps.Logger)
			f.rootNext = ph.ServeRootNext
			uh = newUpstreamHandler(store, QueryBalance)
			uh.withRPA(func(ctx context.Context, endpoint, balanceURL, adapter, loginURLPattern string) (RPASnapshot, error) {
				return queryRPABalance(ctx, endpoint, balanceURL, adapter, deps.RPABookmarksPath, loginURLPattern)
			}, deps.RPACDPURL)
			mh = newMonitorHandler(store)
			msh = newMonitorSiteHandler(store)
			if err := store.BackfillMonitorConfig(context.Background()); err != nil && deps.Logger != nil {
				deps.Logger.Warn("datasource backfill monitor config failed", "err", err)
			}
			// 一次性把 purpose 时期标注的站点搬进 ds_monitor_sites（新表非空即跳过），
			// 让升级的部署无需重新录入监控站点。失败只记日志——登记页仍可手工补录。
			if n, err := store.MigrateMonitorSitesFromLinked(); err != nil {
				if deps.Logger != nil {
					deps.Logger.Warn("datasource migrate monitor sites failed", "err", err)
				}
			} else if n > 0 && deps.Logger != nil {
				deps.Logger.Info("datasource migrated monitor sites from linked purpose", "rows", n)
			}
			f.wireJobs(uh, store, deps)
		}
	}
	f.mountUI(r)
	if oh == nil || lh == nil || ph == nil || uh == nil || mh == nil || msh == nil {
		r.Handle(http.MethodGet, "/api/operate/stations", unavailable)
		r.Handle(http.MethodGet, "/api/linked/sites", unavailable)
		r.Handle(http.MethodGet, "/api/monitor-sites", unavailable)
		r.Handle(http.MethodGet, "/api/upstream/targets", unavailable)
		mountProxyRoutes(r, "/proxy", unavailable)
		mountProxyRoutes(r, "/monitor-proxy", unavailable)
		return
	}
	mountLinkedProxyRoutes(r, ph)
	mountProxyRoutes(r, "/monitor-proxy", ph.ServeMonitor)
	r.Handle(http.MethodGet, "/api/operate/stations", oh.List)
	r.Handle(http.MethodPost, "/api/operate/stations", oh.Upsert)
	r.Handle(http.MethodDelete, "/api/operate/stations", oh.Delete)
	r.Handle(http.MethodPost, "/api/operate/test", oh.Test)
	r.Handle(http.MethodGet, "/api/operate/sql-exec", oh.SqlExecStatus)
	r.Handle(http.MethodPost, "/api/operate/sql-exec", oh.SqlExecToggle)
	r.Handle(http.MethodPost, "/api/operate/sql-exec/whitelist", oh.SqlExecWhitelist)
	r.Handle(http.MethodGet, "/api/linked/sites", lh.List)
	r.Handle(http.MethodPost, "/api/linked/sites", lh.Create)
	r.Handle(http.MethodPut, "/api/linked/sites", lh.Update)
	r.Handle(http.MethodDelete, "/api/linked/sites", lh.Delete)
	r.Handle(http.MethodGet, "/api/monitor-sites", msh.List)
	r.Handle(http.MethodPost, "/api/monitor-sites", msh.Create)
	r.Handle(http.MethodPut, "/api/monitor-sites", msh.Update)
	r.Handle(http.MethodDelete, "/api/monitor-sites", msh.Delete)
	r.Handle(http.MethodGet, "/api/upstream/targets", uh.List)
	r.Handle(http.MethodPost, "/api/upstream/targets", uh.Create)
	r.Handle(http.MethodPut, "/api/upstream/targets/{id}", uh.Update)
	r.Handle(http.MethodDelete, "/api/upstream/targets/{id}", uh.Delete)
	r.Handle(http.MethodGet, "/api/upstream/targets/{id}/trend", uh.Trend)
	r.Handle(http.MethodPost, "/api/upstream/test-connection", uh.TestConn)
	r.Handle(http.MethodPost, "/api/upstream/test-cdp", uh.TestCDP)
	r.Handle(http.MethodGet, "/api/upstream/rpa-adapters", uh.RPAAdapters)
	r.Handle(http.MethodGet, "/api/upstream/export", uh.Export)
	r.Handle(http.MethodGet, "/api/upstream/import/template", uh.ImportTemplate)
	r.Handle(http.MethodPost, "/api/upstream/import/preview", uh.ImportPreview)
	r.Handle(http.MethodPost, "/api/upstream/import/commit", uh.ImportCommit)
	r.Handle(http.MethodPost, "/api/upstream/manual-extract-rpa", uh.ManualExtractRPA)
	r.Handle(http.MethodPut, "/api/monitor/config/{id}", mh.UpsertConfig)
	r.Handle(http.MethodPost, "/api/monitor/ack/{id}", mh.Ack)
}

// wireJobs 构造 poll/daily job，注入 uh.withPoll 供 Create/ImportCommit 后即时采集，并填充 f.jobList。
func (f *Feature) wireJobs(uh *upstreamHandler, store *datasourcestore.Store, deps shell.Deps) {
	rpaFn := rpaQueryFunc(func(ctx context.Context, endpoint, balanceURL, adapter, loginURLPattern string) (RPASnapshot, error) {
		return queryRPABalance(ctx, endpoint, balanceURL, adapter, deps.RPABookmarksPath, loginURLPattern)
	})
	gate := newAlertGate(store, deps.Logger)
	poll := &PollJob{store: store, notify: deps.Notify, gate: gate, queryFn: QueryBalance,
		rpaFn: rpaFn, rpaCDPURL: deps.RPACDPURL, logger: deps.Logger}
	uh.withPoll(poll)
	daily := &DailyJob{store: store, logger: deps.Logger}
	consume := &ConsumeJob{store: store, dailyFn: QueryDailyConsume, totalFn: QueryTotalConsume, logger: deps.Logger}
	uh.withConsumePoll(consume)
	f.jobList = []jobs.Job{
		{Name: "balance.poll", Interval: pollInterval, Run: func(ctx context.Context) error { return poll.runOnce(ctx) }},
		{Name: "balance.daily", Interval: dailyInterval, Run: func(ctx context.Context) error { return daily.runOnce(ctx) }},
		{Name: "datasource.consume", Interval: pollInterval, Run: func(ctx context.Context) error { return consume.runOnce(ctx) }},
	}
}

func mountLinkedProxyRoutes(r shell.Router, h *linkedProxyHandler) {
	r.Handle(http.MethodGet, "/proxy/{id}"+linkedAuthStatusPath, h.AuthStatus)
	r.Handle(http.MethodPost, "/proxy/{id}"+linkedAuthClearPath, h.AuthClear)
	mountProxyRoutes(r, "/proxy", h.Serve)
}

// mountProxyRoutes 为 {prefix}/{id}/{path...} 挂载各 HTTP 方法，全部指向同一 handler。
// {path...} 尾段通配（Go 1.22+）可匹配空串，故 {prefix}/{id}/ 亦命中。
func mountProxyRoutes(r shell.Router, prefix string, h http.HandlerFunc) {
	// ServeMux 的 GET 已覆盖 HEAD。单独注册通配 HEAD 会与更具体的 GET 登录状态路由冲突。
	methods := []string{
		http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete,
		http.MethodPatch, http.MethodOptions,
	}
	for _, m := range methods {
		r.Handle(m, prefix+"/{id}/{path...}", h)
	}
}

// MountRoot 实现 shell.RootMounter：在站点根挂 /_next/* 兜底路由。
// turbopack runtime 硬编码 "/_next/" 做 chunk 寻址（无视 publicPath），反代层若改写
// 该前缀会破坏其 DOM link 匹配、卡死 hydration，故 /_next/ 保持裸路径，由本路由按
// Referer 里的 /f/datasource/proxy/{id}/ 或 view?id= 关联站点回源。ph 为 nil（存储
// 不可用）时不挂载。
func (f *Feature) MountRoot(r shell.Router, _ shell.Deps) {
	if f.rootNext == nil {
		return
	}
	for _, m := range []string{http.MethodGet, http.MethodHead} {
		r.Handle(m, "/_next/{path...}", f.rootNext)
	}
}

// mountUI 挂壳页 + 三 Tab 子页 + 关联系统 iframe 承载页；与 API 是否可用无关，始终挂载。
func (f *Feature) mountUI(r shell.Router) {
	r.Handle(http.MethodGet, "/", f.serveUI)
	r.Handle(http.MethodGet, "/operate", servePage("ui/operate.html"))
	r.Handle(http.MethodGet, "/upstream", servePage("ui/upstream.html"))
	r.Handle(http.MethodGet, "/linked", servePage("ui/linked.html"))
	r.Handle(http.MethodGet, "/view", servePage("ui/view.html"))
	r.Handle(http.MethodGet, "/login", servePage("ui/login.html"))
	r.Handle(http.MethodGet, "/ops-linked", servePage("ui/ops-linked.html"))
	r.Handle(http.MethodGet, "/monitor-sites", servePage("ui/monitor-sites.html"))
	r.Handle(http.MethodGet, "/ops-view", servePage("ui/ops-view.html"))
	// 渠道余额监控已迁移为 SPA 原生页（web/src/features/channel-balance），旧地址转到外壳。
	r.Handle(http.MethodGet, "/monitor", shell.RedirectToApp)
}

// serveUI 返回壳页（顶部三 Tab + iframe），承载 operate/upstream/linked 三个子页片段。
func (f *Feature) serveUI(w http.ResponseWriter, _ *http.Request) {
	b, _ := uiFS.ReadFile("ui/index.html")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(b)
}

// servePage 返回一个从 uiFS 读取指定文件并原样输出的 handler，供三 Tab 子页与 view 页复用。
func servePage(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		b, err := uiFS.ReadFile(path)
		if err != nil {
			http.Error(w, "ui page not found: "+path, http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(b)
	}
}

// unavailable 在存储不可用（无 OPS_SECRET_KEY 等）时回 503。
func unavailable(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "datasource store unavailable (check OPS_SECRET_KEY)", http.StatusServiceUnavailable)
}

func (f *Feature) Jobs() []jobs.Job     { return f.jobList }
func (f *Feature) Migrations() []string { return datasourcestore.Migrations() }
