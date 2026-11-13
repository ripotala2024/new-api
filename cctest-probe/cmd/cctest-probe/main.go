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
	"path/filepath"
	"syscall"
	"time"

	"github.com/joho/godotenv"

	"github.com/QuantumNous/new-api/cctest-probe/internal/availability"
	"github.com/QuantumNous/new-api/cctest-probe/internal/catalog"
	"github.com/QuantumNous/new-api/cctest-probe/internal/cctest"
	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/httpapi"
	"github.com/QuantumNous/new-api/cctest-probe/internal/manualimg"
	"github.com/QuantumNous/new-api/cctest-probe/internal/scheduler"
	"github.com/QuantumNous/new-api/cctest-probe/internal/settings"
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

	// catalogClientTimeout 覆盖 /v1/models 拉取。比 httpClientTimeout 短，
	// 因为它在交互路径上：管理员打开配置页时在等它，而失败只是少个候选
	// 下拉（模型框仍可手输）。
	catalogClientTimeout = 10 * time.Second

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

	dbPath := envOr("CCP_DB_PATH", defaultDBPath)
	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	// 人工实测截图与 SQLite 同在挂卷下，故目录从库路径推导而非另立环境变量。
	// 两个独立路径配置几乎一定会被配到两个卷上，而那会让「备份了库没备份图」
	// 成为常态——库里有记录、图没了，页面上只能降级成「图片文件缺失」。
	images := manualimg.New(filepath.Join(filepath.Dir(dbPath), "manual-tests"))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// 给缩略图上线前的旧截图补生成缩略图。稳定态下是一轮纯 stat，
	// 失败不致命（详见 manualimg.Backfill 的注释）。
	images.Backfill(ctx, st, logger)

	// live 把 yaml 基线与库里的管理员覆盖合成"当前生效配置"。
	// 下游一律读它而不读 cfg，否则配置页改完要重启才生效。
	live, err := settings.New(ctx, cfg, st, logger)
	if err != nil {
		return err
	}
	logConfigSummary(logger, live.Current())

	client := cctest.New(cfg.CCTest.BaseURL, cfg.CCTest.APIKey,
		&http.Client{Timeout: httpClientTimeout})
	runner := scheduler.NewRunner(client, st, live, logger)
	sched, err := scheduler.NewScheduler(runner, live, logger)
	if err != nil {
		return err
	}

	sched.Start(ctx)

	// 可用性检测：自己直连目标站，不经 cctest。
	//
	// 即便 availability.enabled 为 false 也照常启动：开关在每轮开头判，
	// 这样运维在配置页上打开后不必重启。清理任务同理——过期数据该清的
	// 还得清。
	// 探针打可用性专用站，**不是** cfg.TargetURL（那是质量检测的站）。
	prober := availability.NewProber(cfg.Availability.BaseURL,
		&http.Client{Timeout: httpClientTimeout})
	availSched := availability.NewScheduler(prober, st, live, logger)
	availSched.Start(ctx)

	cleaner := availability.NewCleaner(st, live, logger)
	cleaner.Start(ctx)

	// 模型候选清单。超时取得比探针短：这是个交互路径，管理员在等页面，
	// 而拉不到的后果只是少个下拉提示，没必要让配置页卡 60 秒。
	// 两套候选源共用一个 Fetcher 实例不行：base_url 是构造参数。
	// 质量侧打 target_url，可用性侧打 availability.base_url。
	cat := catalog.NewDual(
		catalog.New(cfg.QualityTargetURL(), &http.Client{Timeout: catalogClientTimeout}),
		catalog.New(cfg.Availability.BaseURL, &http.Client{Timeout: catalogClientTimeout}),
	)

	auth := httpapi.NewAuth(adminPassword, logger)
	handler := httpapi.NewServerWithStatic(live, st, sched, availSched, cat, auth,
		images, logger, web.Handler())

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
	// 可用性探针没有付费损失，但等它收尾能避免 SQLite 在写入中途被关掉。
	availSched.Wait()
	cleaner.Wait()
	return nil
}

// logConfigSummary 打印当前生效配置的概要。
//
// 打的是生效值（yaml 叠加管理员覆盖后）而非 yaml 原样：这份日志的用处就是
// 排查"实际在按什么跑"，打原样会在有覆盖时给出误导。revision 字段标明是
// 哪一版覆盖，0 为纯 yaml。
//
// **绝不打印 sk 与 cct- key 的值**，只打长度——日志常被收集到第三方平台，
// 凭据一旦进去就难以收回。
func logConfigSummary(logger *slog.Logger, snap *settings.Snapshot) {
	cfg := snap.Cfg
	logger.Info("已加载配置",
		"settings_revision", snap.Revision,
		"target_url", cfg.QualityTargetURL(),
		"cctest_base", cfg.CCTest.BaseURL,
		"cctest_key_len", len(cfg.CCTest.APIKey),
		// 浅测已停用，不再打印其字段（恒为空值，只会让日志看着像配错了）
		"deep_cron_fallback", cfg.Schedule.Deep.Cron,
		"deep_enabled", cfg.Schedule.Deep.Enabled,
		"deep_token_audit", cfg.Schedule.Deep.CheckTokenUsage,
		"concurrency", cfg.Schedule.Concurrency)

	now := time.Now()
	for _, t := range cfg.QualityScopes() {
		models := t.CatalogModels(cfg.DefaultModels)
		// 打生效后的 cron 而非原始字段：档位没配时原始值为空，
		// 日志里看着像"该档不检测"，而实际是回落到了全局节奏。
		//
		// next_run 一并打出来：cron 对不对不容易一眼看出，而"下次 03:00"
		// 一看就知道是否符合预期。为空表示该档确实永不触发。
		attrs := []any{
			"id", t.ID, "name", t.Name,
			"sk_len", len(t.SK),
			"cron", t.EffectiveCron(cfg.Schedule.Deep.Cron),
			"model_count", len(models),
			"test_model_count", len(t.TestModels(cfg.DefaultModels)),
			"parent_tier", t.ParentTierID,
			"models", models,
		}
		if next, ok := snap.NextRun(t.ID, now); ok {
			attrs = append(attrs, "next_run", next.Format(time.RFC3339))
		} else {
			attrs = append(attrs, "next_run", "无（该档当前不会触发）")
		}
		logger.Info("已加载档位", attrs...)
	}

	logAvailabilitySummary(logger, snap, now)
}

// logAvailabilitySummary 打印可用性配置摘要。
//
// 与质量侧分开打：两者的字段完全不重叠，混在一行会让人分不清
// "cron" 指的是哪个。而不打的后果是运维看不出可用性到底在不在跑——
// 一个每 5 分钟真实打目标站的任务，不该在日志里没有痕迹。
func logAvailabilitySummary(logger *slog.Logger, snap *settings.Snapshot, now time.Time) {
	a := snap.Cfg.Availability
	if !a.Enabled {
		logger.Info("可用性检测已停用（不发起任何探针）")
		return
	}

	// base_url 必须打：它与质量检测的 target_url 是两个不同的站，而
	// "探针打到了错误的站"这种错误在看板上完全看不出来。
	logger.Info("已加载可用性配置",
		"base_url", a.BaseURL,
		"cron_fallback", a.Cron,
		"probe_timeout", a.ProbeTimeout,
		"fail_threshold", a.EffectiveFailThreshold(),
		"recover_threshold", a.EffectiveRecoverThreshold(),
		"retention_days", a.EffectiveRetentionDays(),
		"concurrency", a.Concurrency,
		// 两个计数都打：group_count 是配置里有多少条线路，active 是真的在
		// 探几条。只打前者会让"停用了 5 条"这件事在启动日志里完全无痕。
		"group_count", len(a.Groups),
		"active_group_count", len(a.ActiveGroups()),
		"combo_count", availComboCount(a.ActiveGroups()))

	for _, t := range snap.Cfg.Tiers {
		groups := snap.Cfg.GroupsByTier(t.ID)
		// 没有分组是合法配置（该档不做可用性检测），但必须说出来：
		// 否则"为什么这个档位没有可用性数据"要翻配置才知道。
		if len(groups) == 0 {
			logger.Info("档位未配置可用性检测", "id", t.ID)
			continue
		}
		active := activeOf(groups)
		attrs := []any{
			"id", t.ID,
			"cron", snap.Cfg.EffectiveAvailabilityCron(t.ID),
			"group_count", len(groups),
			"active_group_count", len(active),
			"combo_count", availComboCount(active),
		}
		if next, ok := snap.AvailNextRun(t.ID, now); ok {
			attrs = append(attrs, "next_probe", next.Format(time.RFC3339))
		} else {
			attrs = append(attrs, "next_probe", "无（该档当前不会触发）")
		}
		logger.Info("已加载档位可用性", attrs...)

		// 逐分组一行：23 条线路各自的模型数与是否需要特殊客户端特征。
		// **不打 sk 的任何部分**，连后缀都不打。
		for _, g := range groups {
			gattrs := []any{"group", g.ID, "name", g.Name, "model_count", len(g.Models)}
			if g.ClientProfile != "" {
				gattrs = append(gattrs, "client_profile", g.ClientProfile)
			}
			// 停用优先于"未配置模型"：停用的分组清单通常还留着，
			// 按清单报一行"已加载"会让人以为它还在探。
			if g.Disabled {
				logger.Info("分组已停用（不探测）", gattrs...)
				continue
			}
			if len(g.Models) == 0 {
				logger.Info("分组未配置模型（不探测）", gattrs...)
				continue
			}
			logger.Info("已加载分组", gattrs...)
		}
	}
}

// availComboCount 数 (分组, 模型) 组合总数。
func availComboCount(groups []config.Group) int {
	n := 0
	for _, g := range groups {
		n += len(g.Models)
	}
	return n
}

// activeOf 滤掉停用的分组。
//
// 不复用 AvailabilityConfig.ActiveGroups：那个方法从整份配置出发，而这里
// 要过滤的是已按档位切好的子集。
func activeOf(groups []config.Group) []config.Group {
	out := make([]config.Group, 0, len(groups))
	for _, g := range groups {
		if !g.Disabled {
			out = append(out, g)
		}
	}
	return out
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
