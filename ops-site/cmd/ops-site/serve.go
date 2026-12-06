package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/billingalert"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/channel"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/dashboard"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/datasource"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/errmon"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/latmon"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/logaggr"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/logdegrade"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/logsync"
	// "github.com/QuantumNous/new-api/ops-site/internal/feature/maintenance" // 暂时下线：数据维护操作过于危险，路由不挂载（Task 6：菜单调整）
	"github.com/QuantumNous/new-api/ops-site/internal/feature/mhome"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/modeltest"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/sqltpl"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/userbalance"
	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/authz"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/config"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/dingtalk"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/localstore"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/server"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// allFeatures 返回所有可用功能模块。P1 起在此登记。
// 注：导航分组和展示顺序见 internal/shell/server/group.go 与 server.shellNav。
// 已下线的旧页面保留源码/schema 供回滚，但不在此挂载；logaggr 仅保留内部 trace API。
func allFeatures() []shell.Feature {
	return []shell.Feature{
		// 渠道
		channel.NewFeature(),
		// 日志降级与渠道质量暂不挂载，源码和本地 schema 保留以便回滚。
		// 监控
		// 日志归集不作为菜单入口，但仍为错误监控详情提供链路追踪 API。
		logaggr.NewFeature(),
		errmon.NewFeature(),
		billingalert.NewFeature(),
		latmon.NewFeature(),
		userbalance.NewFeature(),
		// 运维
		datasource.NewFeature(),
		logsync.NewFeature(),
		sqltpl.NewFeature(),
		// maintenance.NewFeature(), // 暂时下线：数据维护操作过于危险，路由不挂载（Task 6：菜单调整）
		// 测试
		modeltest.NewFeature(),
		alert.NewFeature(),
		benchmark.NewFeature(),
		// 移动端入口：挂载序不影响展示，它被 group.go 的 navExcluded 排除出侧栏。
		mhome.NewFeature(),
	}
}

// featureMigrations 返回各本地命名空间(ns) → 建表 DDL 的映射。
// localstore 在某 ns 首次被 LocalDB(ns) 打开时执行对应 DDL（幂等 CREATE TABLE IF NOT EXISTS）。
// 注意 ns 未必等于 feature.ID()，故在此显式登记每个有状态 feature 的 NS。
// 薄客户端(无状态)的 ns 不出现在此 → store.DB(ns, nil)，行为同旧逻辑。
func featureMigrations() map[string][]string {
	return map[string][]string{
		modeltest.NS:    modeltest.Migrations(),
		logdegrade.NS:   logdegrade.Migrations(),
		dashboard.NS:    dashboard.Migrations(),
		benchmark.NS:    benchmark.Migrations(),
		datasource.NS:   datasourcestore.Migrations(),
		logsync.NS:      logsync.Migrations(),
		authz.NS:        authz.Migrations(),
		userbalance.NS:  userbalance.Migrations(),
		errmon.NS:       errmon.Migrations(),
		billingalert.NS: billingalert.Migrations(),
		latmon.NS:       latmon.Migrations(),
	}
}

// buildDeps 从 config 装配 shell.Deps + 本地存储。
// migrationsByNS：ns→DDL，LocalDB 闭包据此在首次开库时建表。
func buildDeps(cfg *config.Config, migrationsByNS map[string][]string) (shell.Deps, *localstore.Store, error) {
	// 数据源站点：本地 SQLite 为唯一真源。registry 空起步，随后从 DB 热加载。
	reg := station.New(nil, "")

	// OPS_SECRET_KEY 为站点令牌 AES 静态加密密钥，属部署必备项，缺失/不足则 fail fast。
	secret := os.Getenv("OPS_SECRET_KEY")
	if len(secret) < 32 {
		return shell.Deps{}, nil, fmt.Errorf("OPS_SECRET_KEY 必须设置且不少于 32 字节")
	}

	httpClient := &http.Client{Timeout: 60 * time.Second}
	upstreamFor := func(id string) upstream.Upstream {
		s, ok := reg.Get(id)
		if !ok {
			return nil
		}
		return upstream.NewClient(s.ID, s.BaseURL, s.SK, s.UID, httpClient)
	}

	var dt notify.DingTalk = notify.Noop{}
	if cfg.DingTalkURL != "" {
		dt = notify.NewWebhookWithSecret(cfg.DingTalkURL, cfg.DingTalkSecret, httpClient)
	}

	store := localstore.New("data")

	// 打开统一数据源库（ds_operate_stations 等表）。
	dsDB, err := store.DB(datasource.NS, datasourcestore.Migrations())
	if err != nil {
		return shell.Deps{}, nil, fmt.Errorf("open datasource db: %w", err)
	}
	ds, err := datasourcestore.New(dsDB, []byte(secret))
	if err != nil {
		return shell.Deps{}, nil, fmt.Errorf("init datasource store: %w", err)
	}
	// 一次性迁移旧三库(station/balance/portal)存量数据：运营站点失败即致命；上游/关联失败仅记录。
	if err := datasource.Migrate("data", ds, []byte(secret), slog.Default()); err != nil {
		return shell.Deps{}, nil, fmt.Errorf("datasource migrate: %w", err)
	}
	// 迁移后若关联系统表仍为空，灌入内置初始站点种子（外部 OPS_LINKED_SEED 可覆盖）。失败仅记录。
	datasource.SeedLinked(ds, slog.Default())
	// 运维系统分类为空时灌入内置初始站点种子（外部 OPS_OPS_SEED 可覆盖）。失败仅记录。
	datasource.SeedOps(ds, slog.Default())
	// 强制从 ds_operate_stations 加载全部运营站点；任一环节失败即硬错误，不回退 yaml。
	recs, err := ds.ListOperate()
	if err != nil {
		return shell.Deps{}, nil, fmt.Errorf("load operate stations: %w", err)
	}
	// 空表合法（运维后续在页面手填）；有记录则整体载入内存注册表。
	sts := make([]station.Station, 0, len(recs))
	defaultID := ""
	for _, r := range recs {
		sts = append(sts, station.Station{
			ID: r.ID, Name: r.Name, BaseURL: r.BaseURL, SK: r.SK, UID: r.UID,
			IsMain: r.IsMain, LatmonDisabled: r.LatmonDisabled, ErrmonDisabled: r.ErrmonDisabled,
			AnalyticsURL: r.AnalyticsURL, AnalyticsSK: r.AnalyticsSK,
		})
		if r.IsDefault {
			defaultID = r.ID
		}
	}
	reg.Reload(sts, defaultID)

	deps := shell.Deps{
		Stations: reg,
		Upstream: upstreamFor,
		TraceUpstream: upstream.NewTraceFactory(reg, upstreamFor, httpClient),
		LocalDB: func(ns string) *sql.DB {
			db, err := store.DB(ns, migrationsByNS[ns])
			if err != nil {
				slog.Default().Error("open local db", "ns", ns, "err", err)
				return nil
			}
			return db
		},
		Notify:           dt,
		Logger:           slog.Default(),
		RPACDPURL:        cfg.RPACDPURL,
		RPABookmarksPath: cfg.RPABookmarksPath,
	}
	if cfg.BillingAlertDingTalkURL != "" {
		deps.BillingAlertNotify = notify.NewWebhookWithSecret(cfg.BillingAlertDingTalkURL, cfg.BillingAlertDingTalkSecret, httpClient)
	}
	if cfg.ErrmonDingTalkURL != "" {
		deps.ErrmonNotify = notify.NewWebhookWithSecret(cfg.ErrmonDingTalkURL, cfg.ErrmonDingTalkSecret, httpClient)
	}
	return deps, store, nil
}

// getUserFromRequest 从 cookie 解析当前登录用户名，失败返回空串。
func getUserFromRequest(r *http.Request, authMgr *auth.Manager) string {
	ck, err := r.Cookie(auth.CookieName)
	if err != nil {
		return ""
	}
	u, ok := authMgr.Verify(ck.Value)
	if !ok {
		return ""
	}
	return u
}

// runServe 启动 HTTP 服务与后台任务，阻塞至收到终止信号。
func runServe(cfg *config.Config) error {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	deps, store, err := buildDeps(cfg, featureMigrations())
	if err != nil {
		return err
	}
	defer store.Close()

	authMgr := auth.New(cfg.SessionKey)
	deps.Actor = func(r *http.Request) string { return getUserFromRequest(r, authMgr) }

	// authz 库 + Store（放在 buildDeps 之后、New 之前）。
	authzDB, err := store.DB(authz.NS, authz.Migrations())
	if err != nil {
		return fmt.Errorf("open authz db: %w", err)
	}
	feats := allFeatures()
	featIDs := make([]string, 0, len(feats))
	for _, f := range feats {
		featIDs = append(featIDs, f.ID())
	}
	authzStore, err := authz.NewStore(authzDB, featIDs)
	if err != nil {
		return fmt.Errorf("init authz store: %w", err)
	}

	dingDB, err := store.DB(dingtalk.NS, dingtalk.Migrations())
	if err != nil {
		return fmt.Errorf("open dingtalk db: %w", err)
	}
	dingTalkAuth, err := dingtalk.NewManaged(dingDB, []byte(os.Getenv("OPS_SECRET_KEY")), &http.Client{Timeout: 15 * time.Second}, func(username string) (int64, bool) {
		user, ok := authzStore.UserByUsername(username)
		if !ok || username == cfg.AdminUser {
			return 0, false
		}
		return user.ID, true
	})
	if err != nil {
		return fmt.Errorf("init managed dingtalk auth: %w", err)
	}
	actor := func(r *http.Request) string {
		if user := server.VerifiedDingTalkUser(r); user != "" {
			return user
		}
		if user, ok := dingTalkAuth.VerifyRequest(r); ok {
			return user
		}
		if cookie, err := r.Cookie(auth.CookieName); err == nil {
			if user, ok := dingTalkAuth.VerifyWebCookie(cookie.Value); ok {
				return user
			}
		}
		return getUserFromRequest(r, authMgr)
	}
	deps.Actor = actor

	// 后置注入 deps.Audit：闭包内取当前登录用户并写细粒度审计。
	deps.Audit = func(featureID, detail string, r *http.Request) {
		user := actor(r)
		_ = authzStore.WriteAudit(authz.AuditEntry{
			TS:         time.Now().Unix(),
			Username:   user,
			FeatureID:  featureID,
			Method:     r.Method,
			Path:       r.URL.Path,
			Station:    r.URL.Query().Get("station"),
			StatusCode: http.StatusOK, // feature 侧成功后才调 Audit，故固定 200
			Detail:     detail,
		})
	}

	srv := server.New(server.Options{
		Logger:        logger,
		Auth:          authMgr,
		AdminUser:     cfg.AdminUser,
		AdminPass:     cfg.AdminPassword,
		AllFeatures:   feats,
		Deps:          deps,
		Authz:         authzStore,
		AllFeatureIDs: featIDs,
		DingTalk:      dingTalkAuth,
	})

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	sched := jobs.NewScheduler(logger)
	sched.Register(srv.Jobs()...)
	sched.Register(authzStore.AuditCleanupJob(90 * 24 * time.Hour))
	sched.Start(ctx)

	httpServer := &http.Server{Addr: ":" + cfg.Port, Handler: srv.Handler()}
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutCtx)
	}()

	logger.Info("ops-site listening", "port", cfg.Port)
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("listen: %w", err)
	}
	sched.Wait()
	logger.Info("ops-site stopped")
	return nil
}
