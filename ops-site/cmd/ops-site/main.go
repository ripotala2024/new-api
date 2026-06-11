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
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/alert/fallbackmail"
	adminhealth "github.com/QuantumNous/new-api/ops-site/internal/admin/health"
	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/cron"
	"github.com/QuantumNous/new-api/ops-site/internal/cron/jobs/dummytick"
	"github.com/QuantumNous/new-api/ops-site/internal/cron/probe"
	"github.com/QuantumNous/new-api/ops-site/internal/job/erroraggr"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/mainstation/channelcache"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/schemaassert"
	"github.com/QuantumNous/new-api/ops-site/internal/secret"
	"github.com/QuantumNous/new-api/ops-site/internal/server"
	"github.com/QuantumNous/new-api/ops-site/internal/service/archive"
	"github.com/QuantumNous/new-api/ops-site/internal/service/balancepoll"
	portalsvc "github.com/QuantumNous/new-api/ops-site/internal/service/portal"
	"github.com/QuantumNous/new-api/ops-site/internal/service/selfcheck"
	"github.com/QuantumNous/new-api/ops-site/internal/service/urlvalidator"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/adminclient"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/providerclient"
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

		// 初始化 secret manager（必须先于 sqlexecclient.New，让 admin token 走 secret store）
		secretMgr := secret.New(db, []byte(cfg.SecretKey))

		// 2. 创建 sqlexecclient（用于 schema 断言）
		client, err := sqlexecclient.New(&sqlexecclient.Config{
			MainStationURL:        cfg.MainStationURL,
			AdminToken:            cfg.AdminTokenBootstrap,
			AdminUserId:           cfg.AdminUserIdBootstrap,
			SqlExecMaxConcurrency: cfg.SqlExecMaxConcurrency,
			SqlExecTimeoutMs:      cfg.SqlExecTimeoutMs,
		}, secretMgr)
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

		if err := bootstrapPortalLinks(ctx, db); err != nil {
			return fmt.Errorf("bootstrap portal_links: %w", err)
		}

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

		// 3a. 启动期 admin token 健康探测
		if client != nil {
			tok, uid, err := client.MustAuth(ctx)
			if err != nil {
				log.Printf("[health] admin token probe skipped: %v", err)
				adminhealth.MarkUnhealthy("probe failed: "+err.Error(), adminhealth.SourceStartupProbe)
			} else {
				healthy, reason := adminhealth.ProbeAdminToken(ctx, cfg.MainStationURL, tok, uid, 3*time.Second)
				if !healthy {
					log.Printf("[health] admin token startup probe FAIL: %s", reason)
					adminhealth.MarkUnhealthy(reason, adminhealth.SourceStartupProbe)
				} else if reason != "" {
					log.Printf("[health] admin token startup probe WARN: %s", reason)
				} else {
					log.Println("[health] admin token startup probe OK")
				}
			}
		} else {
			// client==nil 说明 ErrNoAdminToken，标记但不阻塞启动
			adminhealth.MarkUnhealthy("no admin token configured", adminhealth.SourceStartupProbe)
		}

		// 3b. 初始化 alert dispatcher（必须在 cron 之前；secretMgr 已在 sqlexecclient.New 之前初始化）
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

		// 注册 probe_tick job (Story 1.1 + 1.2 + 1.3)
		// alertDispatcher 适配器：使用包级 alert.Send 函数
		alertDispatcher := &alertDispatcherAdapter{}
		auditor := audit.New(db)
		probeHistoryRepo := opsdb.NewProbeHistoryRepo(db)

		// 主站只读探活走 sqlexecclient HTTP，依赖 admin token；缺失时 client==nil。
		// 此时 probe_tick 链路（channelCache.GetEnabled → probe → disabler）全部不可用，
		// 整体跳过注册，避免 *sqlexecclient.Client(nil).Exec 触发 nil pointer panic。
		// 与下方 mainstation_error_aggregation 的兜底语义保持一致。
		// 注意：channelCache / probeRepo / prober / adminClient / probeJob 在
		// 后续 server.NewRouter / shutdown 路径中复用，无 token 时这些变量保持 nil，
		// 调用方需自行承担 nil 守护（router 已具备）。
		var (
			channelCache *channelcache.ChannelCache
			probeRepo    *opsdb.ProbeRepo
			prober       *probe.DefaultProber
			adminClient  *adminclient.Client
			probeJob     *probe.ProbeJob
		)
		if client != nil {
			channelCache = channelcache.NewChannelCache(client, 60*time.Second)
			prober = probe.NewDefaultProber()
			probeRepo = opsdb.NewProbeRepo(db)

			// 初始化 adminclient（Story 1.3，用于 disabler 调用主站 API）
			ac, err := adminclient.New(
				adminclient.Config{
					MainStationURL:    cfg.MainStationURL,
					AdminAPITimeoutMs: cfg.AdminAPITimeoutMs,
					BackoffMs:         parseBackoffMs(cfg.AdminAPIBackoffMs),
				},
				secretMgr,
				auditor,
			)
			if err != nil {
				return fmt.Errorf("create adminclient: %w", err)
			}
			adminClient = ac

			// 初始化 evaluator（Story 1.2）
			ruleRepo := opsdb.NewDegradationRuleRepo(db)
			evaluator := probe.NewEvaluator(ruleRepo, probeHistoryRepo, time.Duration(cfg.RuleCacheTTLSec)*time.Second)

			// 初始化 disabler 并启动 worker pool（Story 1.3）
			disabler := probe.NewDisabler(
				adminClient,
				channelCache,
				auditor,
				alertDispatcher,
				cfg.DisablerWorkers,
				cfg.DisablerQueueSize,
			)
			disabler.Start()

			probeJob = probe.NewProbeJob(channelCache, prober, probeRepo, cfg.ProbeConcurrency, evaluator, disabler)

			if err := cron.RegisterJob(cron.JobSpec{
				Name:     "probe_tick",
				Schedule: cfg.ProbeInterval,
				Run:      probeJob.Tick,
				OnError:  cron.AlertOnConsecutiveFailures(cfg.CronFailThreshold),
				Timeout:  120 * time.Second, // 2分钟超时
			}); err != nil {
				return fmt.Errorf("register probe_tick: %w", err)
			}
			log.Printf("[ops-site] probe_tick job registered")
		} else {
			log.Printf("[ops-site] probe_tick skipped (no admin token)")
		}

		// 注册 error aggregation jobs（Story 2.1-2.3）
		watermarkRepo := opsdb.NewCronWatermarkRepo(db)
		errorRepo := opsdb.NewErrorAggregationRepo(db)

		// probe 错误聚合（始终注册）
		probeErrorSource := erroraggr.NewProbeErrorSource(probeHistoryRepo)
		probeErrAggJob := erroraggr.NewProbeJob(erroraggr.Dependencies{
			DB:            db,
			Source:        probeErrorSource,
			WindowMinutes: cfg.ErrorAggWindowMinutes,
			WatermarkRepo: watermarkRepo,
			ErrorRepo:     errorRepo,
		})
		if err := cron.RegisterJob(cron.JobSpec{
			Name:     "probe_error_aggregation",
			Schedule: cfg.ErrorAggInterval,
			Run:      probeErrAggJob.Run,
			OnError:  cron.AlertOnConsecutiveFailures(cfg.CronFailThreshold),
			Timeout:  60 * time.Second,
		}); err != nil {
			return fmt.Errorf("register probe_error_aggregation: %w", err)
		}

		// 主站错误聚合（走 sqlexecclient HTTP，不再直连 PG）。
		// 无 admin token 时 client==nil，跳过注册（与 schema-assert 的兜底语义一致）。
		if client != nil {
			mainStationSource := erroraggr.NewMainStationSource(client)
			mainErrAggJob := erroraggr.NewMainStationJob(erroraggr.Dependencies{
				DB:            db,
				Source:        mainStationSource,
				WindowMinutes: cfg.ErrorAggWindowMinutes,
				WatermarkRepo: watermarkRepo,
				ErrorRepo:     errorRepo,
			})
			if err := cron.RegisterJob(cron.JobSpec{
				Name:     "mainstation_error_aggregation",
				Schedule: cfg.ErrorAggInterval,
				Run:      mainErrAggJob.Run,
				OnError:  cron.AlertOnConsecutiveFailures(cfg.CronFailThreshold),
				Timeout:  5 * time.Minute,
			}); err != nil {
				return fmt.Errorf("register mainstation_error_aggregation: %w", err)
			}
			log.Printf("[ops-site] mainstation_error_aggregation job registered (sqlexecclient)")
		} else {
			log.Printf("[ops-site] mainstation_error_aggregation skipped (no admin token)")
		}

		// 注册 balance_poll 任务 (Story 3.1 + 3.3)
		providerClient := providerclient.NewProviderClient(&secretStoreAdapter{mgr: secretMgr})
		balancePoller := balancepoll.NewPoller(db, providerClient, &balanceAlerterAdapter{dispatcher: alertDispatcher})

		if err := cron.RegisterJob(cron.JobSpec{
			Name:     "balance_poll",
			Schedule: "0 * * * *", // 每小时整点
			Run:      func(ctx context.Context) error { return balancePoller.PollAll() },
			OnError:  cron.AlertOnConsecutiveFailures(cfg.CronFailThreshold),
			Timeout:  10 * time.Minute, // 余额查询可能较慢
		}); err != nil {
			return fmt.Errorf("register balance_poll: %w", err)
		}

		if err := cron.RegisterJob(cron.JobSpec{
			Name:     "balance_persistent_check",
			Schedule: "0 */6 * * *", // 每 6 小时
			Run:      func(ctx context.Context) error { return balancePoller.CheckPersistentInsufficient() },
			OnError:  cron.AlertOnConsecutiveFailures(cfg.CronFailThreshold),
			Timeout:  5 * time.Minute,
		}); err != nil {
			return fmt.Errorf("register balance_persistent_check: %w", err)
		}

		// 注册 archive_rotate job（Epic 7，月初 00:00 UTC 滚动归档）
		archiver := archive.NewArchiver(db, cfg.ArchiveDir, cfg.ArchiveDays)
		if err := cron.RegisterJob(cron.JobSpec{
			Name:     "archive_rotate",
			Schedule: "0 0 1 * *",
			Run: func(ctx context.Context) error {
				return archiver.Run(ctx, time.Now().UTC())
			},
			OnError: cron.AlertOnConsecutiveFailures(cfg.CronFailThreshold),
			Timeout: 10 * time.Minute,
		}); err != nil {
			return fmt.Errorf("register archive_rotate: %w", err)
		}

		// === Story 7.2: selfcheck ===
		// 启动期校验兜底 SMTP（缺失 → 仅日志告警，不阻断启动）
		if err := cfg.FallbackSMTP.Validate(); err != nil {
			log.Printf("[selfcheck] WARN: fallback SMTP not configured (%v), critical failures will fall back to generic dispatcher", err)
		}

		if client == nil {
			// admin token 未配置时跳过 selfcheck（无法执行 mainstation PG 检查）
			log.Println("[selfcheck] skipped (no admin token / sqlexec client unavailable)")
		} else {
			fallbackSender := fallbackmail.NewSender(cfg.FallbackSMTP)
			selfcheckRunner := selfcheck.NewRunner(
				db, client, adminClient, fallbackSender,
				nil,         // channels nil → 跳过渠道可用性检查（渠道状态由 alert dispatcher 自管）
				cfg.ArchiveDir,
			)

			if err := cron.RegisterJob(cron.JobSpec{
				Name:     "selfcheck",
				Schedule: "0 1 1 * *", // 月初 01:00 UTC，避开 archive_rotate 的 00:00
				Run: func(ctx context.Context) error {
					_, err := selfcheckRunner.Run(ctx, time.Now().UTC())
					return err
				},
				OnError: nil, // selfcheck 是兜底机制，不串联连续失败告警
				Timeout: 10 * time.Minute,
			}); err != nil {
				return fmt.Errorf("register selfcheck: %w", err)
			}
		}

		// 启动调度器
		startCtx, startCancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := cron.Start(startCtx); err != nil {
			startCancel()
			return fmt.Errorf("cron start: %w", err)
		}
		startCancel()

		// 4. router 装配（balancePoller 供 /balance/stations/:id/poll 手动查询复用）
		router := server.NewRouter(cfg, db, secretMgr, client, probeRepo, prober, probeHistoryRepo, adminClient, channelCache, balancePoller)
		log.Printf("[ops-site] router ready")

		// 4.1 启动期 portal_link 数据扫描：把违反新 SSRF 规则的旧链接禁用并写审计（C11 follow-up）
		rescanCtx, rescanCancel := context.WithTimeout(context.Background(), 30*time.Second)
		rescanRes := portalsvc.RescanAndDisableInvalid(rescanCtx, db, portalValidatorMode(cfg))
		rescanCancel()
		log.Printf("[ops-site] portal_link rescan: scanned=%d disabled=%d errors=%d",
			rescanRes.Scanned, rescanRes.Disabled, len(rescanRes.Errors))
		for _, e := range rescanRes.Errors {
			log.Printf("[ops-site] portal_link rescan error: %v", e)
		}

		// 5. 监听（带 graceful shutdown）
		addr := fmt.Sprintf(":%d", cfg.Port)
		log.Printf("[ops-site] listening on %s", addr)

		srv := &http.Server{Addr: addr, Handler: server.StripBasePath(router, cfg.BasePath)}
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

		// 顺序：HTTP → disabler → cron（见 Story 0.5 + 1.3 设计）
		_ = srv.Shutdown(shutdownCtx)

		// 等待 disabler 队列清空（Story 1.3）
		// probeJob 在无 admin token 时未注册（client==nil），跳过 disabler shutdown
		if probeJob != nil {
			log.Println("[ops-site] waiting for disabler to drain queue...")
			if err := probeJob.Disabler().Shutdown(30 * time.Second); err != nil {
				log.Printf("[ops-site] disabler shutdown timeout: %v", err)
			}
		}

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

		// 开 opsdb + secret manager（admin token 经 secret store 取）
		db, err := opsdb.Open(cfg)
		if err != nil {
			return fmt.Errorf("opsdb open: %w", err)
		}
		secretMgr := secret.New(db, []byte(cfg.SecretKey))

		client, err := sqlexecclient.New(&sqlexecclient.Config{
			MainStationURL:        cfg.MainStationURL,
			AdminToken:            cfg.AdminTokenBootstrap,
			AdminUserId:           cfg.AdminUserIdBootstrap,
			SqlExecMaxConcurrency: cfg.SqlExecMaxConcurrency,
			SqlExecTimeoutMs:      cfg.SqlExecTimeoutMs,
		}, secretMgr)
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
}

// alertDispatcherAdapter 适配器：将包级 alert.Send 包装为 alert.Dispatcher 接口
type alertDispatcherAdapter struct{}

func (a *alertDispatcherAdapter) Send(ctx context.Context, event alert.Event) error {
	return alert.Send(ctx, event)
}

// balanceAlerterAdapter 适配器：将 alert.Dispatcher 包装为 balancepoll.Alerter 接口
// balancepoll.Alerter.Send(alert interface{}) error → 转换为 alert.Event 发送
type balanceAlerterAdapter struct {
	dispatcher alert.Dispatcher
}

func (a *balanceAlerterAdapter) Send(evt interface{}) error {
	var alertEvent alert.Event
	alertEvent.RuleID = "balance_monitor"

	// balancepoll.Alert 是 struct，直接断言提取字段
	if ba, ok := evt.(balancepoll.Alert); ok {
		alertEvent.DedupKey = ba.DedupKey
		alertEvent.Title = ba.Title
		alertEvent.Body = ba.Message
		alertEvent.Severity = alert.SeverityError
	} else {
		// fallback：格式化为 Body
		alertEvent.Title = "余额告警"
		alertEvent.Body = fmt.Sprintf("%+v", evt)
		alertEvent.Severity = alert.SeverityError
	}

	return a.dispatcher.Send(context.Background(), alertEvent)
}

// secretStoreAdapter 适配器：将 secret.Manager 包装为 providerclient.SecretStore 接口
// secret.Manager.Get(ctx, name) → SecretStore.Get(key)
type secretStoreAdapter struct {
	mgr secret.Manager
}

func (s *secretStoreAdapter) Get(key string) (string, error) {
	return s.mgr.Get(context.Background(), key)
}

// parseBackoffMs 解析逗号分隔的 backoff 毫秒数字符串
func parseBackoffMs(s string) []int {
	parts := strings.Split(s, ",")
	result := make([]int, 0, len(parts))
	for _, p := range parts {
		if v, err := strconv.Atoi(strings.TrimSpace(p)); err == nil && v > 0 {
			result = append(result, v)
		}
	}
	return result
}

// portalValidatorMode 与 server.urlValidatorMode 同源；这里复制一份避免循环依赖。
func portalValidatorMode(cfg *config.Config) urlvalidator.Mode {
	if cfg.IsDev() {
		return urlvalidator.ModeDev
	}
	return urlvalidator.ModeProd
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
