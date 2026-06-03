package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/secret"
	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/cron"
	"github.com/QuantumNous/new-api/ops-site/internal/cron/jobs/dummytick"
	"github.com/QuantumNous/new-api/ops-site/internal/cron/probe"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/mainstation/channelcache"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/schemaassert"
	"github.com/QuantumNous/new-api/ops-site/internal/server"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "ops-site",
	Short: "ops-site management tool",
}

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Start ops-site HTTP server",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}
		log.Printf("[ops-site] config loaded (mode=%s, port=%d)", cfg.Mode, cfg.Port)

		// 1. 自有 SQLite 打开 + 顺序执行 baseline 迁移
		db, err := opsdb.Open(cfg)
		if err != nil {
			return fmt.Errorf("opsdb open failed: %w", err)
		}
		applied, err := opsdb.Migrate(db, opsdb.MigrationsFS)
		if err != nil {
			return fmt.Errorf("opsdb migrate failed: %w", err)
		}
		log.Printf("[ops-site] opsdb opened (path=%s, applied=%d)", cfg.DBPath, applied)

		// 初始化 audit 包级全局 db（供 audit.Write 使用）
		audit.Init(db)

		// 2. 创建 sqlexecclient（用于 schema 断言）
		client, err := sqlexecclient.New(&sqlexecclient.Config{
			MainStationURL:        cfg.MainStationURL,
			AdminToken:            cfg.AdminTokenBootstrap,
			SqlExecMaxConcurrency: cfg.SqlExecMaxConcurrency,
			SqlExecTimeoutMs:      cfg.SqlExecTimeoutMs,
		})
		if err != nil {
			// admin token 缺失时跳过 schema 断言
			if errors.Is(err, sqlexecclient.ErrNoAdminToken) {
				log.Println("[schema-assert] skipped (no admin token)")
			} else {
				return fmt.Errorf("create sqlexec client: %w", err)
			}
		}

		// 3. 执行 schema 断言
		// 注意：不能直接 `var executor SqlExecutor = client`，
		// 当 client==nil(*Client) 时会生成非 nil interface 导致 Assert 内部 panic
		var executor schemaassert.SqlExecutor
		if client != nil {
			executor = client
		}
		if cfg.Mode == "prod" && executor == nil {
			return fmt.Errorf("sql_executor must be wired in prod mode")
		}

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		diffs, err := schemaassert.Assert(ctx, executor, schemaassert.MainstationSpecs)
		switch {
		case err != nil:
			log.Printf("[schema-assert-error] %v", err)
			return err
		case executor == nil:
			log.Printf("[schema-assert] skipped: sql_executor not yet available")
		case len(diffs) == 0:
			log.Printf("[schema-assert] 0 drifts")
		default:
			// 分页打印 + 退出（AC-3）
			if _, perr := schemaassert.PrintDiffs(diffs, 0); perr != nil {
				log.Printf("[schema-assert-error] print diffs: %v", perr)
			}
			return fmt.Errorf("%d drifts detected (fail-fast)", len(diffs))
		}

		// 3b. 初始化 secret manager + alert dispatcher（必须在 cron 之前）
		secretMgr := secret.New(db, []byte(cfg.SecretKey))
		alert.Init(db, secretMgr, cfg.Alert.DefaultChannels, cfg.Alert.DedupWindowSec, cfg.Alert.TimeoutSec)
		log.Printf("[alert] dispatcher ready (default_channels=%v, dedup_window=%ds, fallback_smtp=%s)",
			cfg.Alert.DefaultChannels, cfg.Alert.DedupWindowSec, cfg.Alert.FallbackSMTPHost)
		alert.ScanAlertRuleParamsAtStartup(context.Background(), db)

		// 3c. 初始化 cron 调度器
		cron.Init(db, cfg)

		// 注册 W0 PoC dummy_tick job
		if err := cron.RegisterJob(cron.JobSpec{
			Name:     "dummy_tick",
			Schedule: "*/1 * * * *",
			Run:      dummytick.Run,
			OnError:  cron.AlertOnConsecutiveFailures(cfg.CronFailThreshold),
		}); err != nil {
			return fmt.Errorf("register dummy_tick: %w", err)
		}

		// 注册 probe_tick job (Story 1.1)
		channelCache := channelcache.NewChannelCache(client, 60*time.Second)
		prober := probe.NewDefaultProber()
		probeRepo := opsdb.NewProbeRepo(db)
		probeJob := probe.NewProbeJob(channelCache, prober, probeRepo, cfg.ProbeConcurrency)

		if err := cron.RegisterJob(cron.JobSpec{
			Name:     "probe_tick",
			Schedule: cfg.ProbeInterval,
			Run:      probeJob.Tick,
			OnError:  cron.AlertOnConsecutiveFailures(cfg.CronFailThreshold),
			Timeout:  120 * time.Second, // 2分钟超时
		}); err != nil {
			return fmt.Errorf("register probe_tick: %w", err)
		}

		// 启动调度器
		startCtx, startCancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := cron.Start(startCtx); err != nil {
			startCancel()
			return fmt.Errorf("cron start: %w", err)
		}
		startCancel()

		// 4. router 装配
		router := server.NewRouter(cfg, db)
		log.Printf("[ops-site] router ready")

		// 5. 监听（带 graceful shutdown）
		addr := fmt.Sprintf(":%d", cfg.Port)
		log.Printf("[ops-site] listening on %s", addr)

		srv := &http.Server{Addr: addr, Handler: router}
		quit := make(chan os.Signal, 1)
		signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

		go func() {
			if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				log.Printf("[ops-site] server error: %v", err)
			}
		}()

		<-quit
		log.Println("[ops-site] shutting down...")

		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(),
			time.Duration(cfg.CronShutdownGraceSec)*time.Second+5*time.Second)
		defer shutdownCancel()

		// 顺序：HTTP → cron（见 Story 0.5 设计）
		_ = srv.Shutdown(shutdownCtx)
		_ = cron.Shutdown(shutdownCtx)
		log.Println("[ops-site] shutdown complete")
		return nil
	},
}

var bootstrapCmd = &cobra.Command{
	Use:   "bootstrap-sql-templates",
	Short: "Register SQL templates to mainstation",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}

		client, err := sqlexecclient.New(&sqlexecclient.Config{
			MainStationURL:        cfg.MainStationURL,
			AdminToken:            cfg.AdminTokenBootstrap,
			SqlExecMaxConcurrency: cfg.SqlExecMaxConcurrency,
			SqlExecTimeoutMs:      cfg.SqlExecTimeoutMs,
		})
		if err != nil {
			return fmt.Errorf("create client: %w", err)
		}

		templates, err := sqlexecclient.LoadTemplates()
		if err != nil {
			return fmt.Errorf("load templates: %w", err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		created, updated := 0, 0
		for _, tmpl := range templates {
			// 从 JSON 提取模板名
			var meta struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(tmpl.JSONData, &meta); err != nil {
				return fmt.Errorf("parse %s: %w", tmpl.Name, err)
			}

			exists, err := client.GetTemplate(ctx, meta.Name)
			if err != nil {
				return fmt.Errorf("check %s: %w", meta.Name, err)
			}

			if exists {
				if err := client.UpdateTemplate(ctx, meta.Name, tmpl.JSONData); err != nil {
					return fmt.Errorf("update %s: %w", meta.Name, err)
				}
				updated++
			} else {
				if err := client.CreateTemplate(ctx, tmpl.JSONData); err != nil {
					return fmt.Errorf("create %s: %w", meta.Name, err)
				}
				created++
			}
		}

		fmt.Printf("bootstrap-sql-templates: created=%d, updated=%d\n", created, updated)
		return nil
	},
}

func init() {
	rootCmd.AddCommand(serveCmd)
	rootCmd.AddCommand(bootstrapCmd)
	rootCmd.AddCommand(bootstrapAlertSecretsCmd)
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
