// Command cctest-probe 是模型探测监控服务。
//
// 它按配置的档位与模型，定时通过 cctest.ai 探测本站对外交付的模型是否被
// 上游掺假或降智，结果留痕到 SQLite，并以 Portal 形式展示：管理员看全量
// 明细并可手工触发，普通用户看脱敏后的判定与归因结论。
//
// 与主站零代码耦合：本服务不 import 主站任何包，也不读它的数据库。检测请求
// 由 cctest.ai 用我们提供的 sk 发起，故检测会在主站产生真实调用与计费。
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/joho/godotenv"

	"github.com/QuantumNous/new-api/cctest-probe/internal/cctest"
	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/httpapi"
	"github.com/QuantumNous/new-api/cctest-probe/internal/scheduler"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
	"github.com/QuantumNous/new-api/cctest-probe/internal/web"
)

const (
	defaultPort       = "3100"
	defaultConfigPath = "probe.yaml"
	defaultDBPath     = "./data/probe.db"

	// httpClientTimeout 覆盖单次 cctest 调用。轮询是逐次短请求，
	// 深测的长耗时由 task_timeout 控制而非单请求超时。
	httpClientTimeout = 60 * time.Second

	shutdownGrace = 15 * time.Second
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "启动失败:", err)
		os.Exit(1)
	}
}

func run() error {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	// .env 不存在不是错误：生产环境可能直接用容器环境变量。
	if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
		logger.Debug("未加载 .env", "err", err)
	}

	cfg, err := config.Load(envOr("CCP_CONFIG", defaultConfigPath))
	if err != nil {
		return err
	}

	adminPassword := os.Getenv("CCP_ADMIN_PASSWORD")
	if adminPassword == "" {
		// 空密码会让管理员层形同虚设，而这个服务默认把一部分数据公开到公网。
		return errors.New("CCP_ADMIN_PASSWORD 不能为空")
	}

	logConfigSummary(logger, cfg)

	st, err := store.Open(envOr("CCP_DB_PATH", defaultDBPath))
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	client := cctest.New(cfg.CCTest.BaseURL, cfg.CCTest.APIKey,
		&http.Client{Timeout: httpClientTimeout})
	runner := scheduler.NewRunner(client, st, cfg, logger)
	sched, err := scheduler.NewScheduler(runner, cfg, logger)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	sched.Start(ctx)

	auth := httpapi.NewAuth(adminPassword, logger)
	handler := httpapi.NewServerWithStatic(cfg, st, sched, auth, logger, web.Handler())

	srv := &http.Server{
		Addr:              ":" + envOr("CCP_PORT", defaultPort),
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("HTTP 服务启动", "addr", srv.Addr,
			"public_enabled", cfg.Public.Enabled)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		logger.Info("收到停止信号，正在收尾")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("HTTP 服务关闭超时", "err", err)
	}
	// 等调度器把在跑的检测收尾：中途掐断会留下 running 状态的记录，
	// 虽然下次启动会清理，但白白浪费已付费的那次检测。
	sched.Wait()
	return nil
}

// logConfigSummary 打印已加载的配置概要。
//
// **绝不打印 sk 与 cct- key 的值**，只打长度——日志常被收集到第三方平台，
// 凭据一旦进去就难以收回。
func logConfigSummary(logger *slog.Logger, cfg *config.Config) {
	logger.Info("已加载配置",
		"target_url", cfg.TargetURL,
		"cctest_base", cfg.CCTest.BaseURL,
		"cctest_key_len", len(cfg.CCTest.APIKey),
		// 浅测已停用，不再打印其字段（恒为空值，只会让日志看着像配错了）
		"deep_cron_fallback", cfg.Schedule.Deep.Cron,
		"deep_enabled", cfg.Schedule.Deep.Enabled,
		"deep_token_audit", cfg.Schedule.Deep.CheckTokenUsage,
		"concurrency", cfg.Schedule.Concurrency)

	for _, t := range cfg.Tiers {
		models := t.EffectiveModels(cfg.DefaultModels)
		// 打生效后的 cron 而非原始字段：档位没配时原始值为空，
		// 日志里看着像"该档不检测"，而实际是回落到了全局节奏。
		logger.Info("已加载档位",
			"id", t.ID, "name", t.Name,
			"sk_len", len(t.SK),
			"cron", t.EffectiveCron(cfg.Schedule.Deep.Cron),
			"model_count", len(models),
			"models", models)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
