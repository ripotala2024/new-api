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

	"github.com/QuantumNous/new-api/ops-site/internal/feature/channel"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/maintenance"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/modeltest"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/portal"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/report"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/sqltpl"
	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/config"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/localstore"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/server"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// allFeatures 返回所有可用功能模块。P1 起在此登记。
func allFeatures() []shell.Feature {
	return []shell.Feature{
		channel.NewFeature(),
		report.NewFeature(),
		sqltpl.NewFeature(),
		maintenance.NewFeature(),
		modeltest.NewFeature(),
		portal.NewFeature(),
		// P3 续加 balance/logdegrade/alert/dashboard
	}
}

// buildDeps 从 config 装配 shell.Deps + 本地存储。
func buildDeps(cfg *config.Config) (shell.Deps, *localstore.Store, error) {
	sts := make([]station.Station, 0, len(cfg.Stations))
	for _, s := range cfg.Stations {
		sts = append(sts, station.Station{ID: s.ID, Name: s.Name, BaseURL: s.BaseURL, SK: s.SK, UID: s.UID})
	}
	reg := station.New(sts, cfg.DefaultStation)

	httpClient := &http.Client{Timeout: 15 * time.Second}
	upstreamFor := func(id string) upstream.Upstream {
		s, ok := reg.Get(id)
		if !ok {
			return nil
		}
		return upstream.NewClient(s.ID, s.BaseURL, s.SK, s.UID, httpClient)
	}

	var dt notify.DingTalk = notify.Noop{}
	if cfg.DingTalkURL != "" {
		dt = notify.NewWebhook(cfg.DingTalkURL, httpClient)
	}

	store := localstore.New("data")
	deps := shell.Deps{
		Stations: reg,
		Upstream: upstreamFor,
		LocalDB: func(ns string) *sql.DB {
			db, err := store.DB(ns, nil)
			if err != nil {
				slog.Default().Error("open local db", "ns", ns, "err", err)
				return nil
			}
			return db
		},
		Notify: dt,
		Logger: slog.Default(),
	}
	return deps, store, nil
}

// runServe 启动 HTTP 服务与后台任务，阻塞至收到终止信号。
func runServe(cfg *config.Config) error {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	deps, store, err := buildDeps(cfg)
	if err != nil {
		return err
	}
	defer store.Close()

	authMgr := auth.New(cfg.SessionKey)
	srv := server.New(server.Options{
		Logger:      logger,
		Auth:        authMgr,
		AdminUser:   cfg.AdminUser,
		AdminPass:   cfg.AdminPassword,
		Features:    cfg.Features,
		AllFeatures: allFeatures(),
		Deps:        deps,
	})

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	sched := jobs.NewScheduler(logger)
	sched.Register(srv.Jobs()...)
	sched.Start(ctx)

	httpServer := &http.Server{Addr: ":" + cfg.Port, Handler: srv.Handler()}
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutCtx)
	}()

	logger.Info("ops-site listening", "port", cfg.Port, "features", cfg.Features)
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("listen: %w", err)
	}
	sched.Wait()
	logger.Info("ops-site stopped")
	return nil
}
