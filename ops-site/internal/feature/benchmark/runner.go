package benchmark

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/client"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/metrics"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/prompts"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/recorder"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/store"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/worker"
	"github.com/google/uuid"
)

// retainDays 是压测请求记录的本地保留天数（移植自原 storage.retain_days 默认值）。
const retainDays = 7

// runner 持有压测运行期的全部装配状态（store/聚合器/记录器/调度器/客户端）。
// 移植自原 benchmark cmd/main.go 的装配逻辑 + server.Server 的内部字段。
type runner struct {
	cfg     *config.Config
	st      *store.Store
	agg     *metrics.Aggregator
	rec     *recorder.Recorder
	sched   *worker.Scheduler
	clients map[string]*client.Client
	runID   string
	logger  *slog.Logger
	ready   bool   // SK 缺失或 config 加载失败时为 false，API 降级而非 panic
	initErr string // 初始化失败原因（暴露给 /api/config）
}

// newRunner 从 embed 资源 + 注入的 SK 装配 runner。
// SK 为空或 config 不合法时返回 ready=false 的降级 runner（不报 fatal，页面提示而已）。
func newRunner(db *sql.DB, sk string, logger *slog.Logger) *runner {
	if logger == nil {
		logger = slog.Default()
	}
	r := &runner{logger: logger, st: store.NewStore(db)}

	if sk == "" {
		r.initErr = "OPS_BENCH_SK 未配置：压测需要独立的 relay 例外 SK（铁律7例外）"
		logger.Warn("benchmark: " + r.initErr)
		return r
	}

	rawCfg, err := assetsFS.ReadFile("assets/config.yaml")
	if err != nil {
		r.initErr = "读取内嵌 config.yaml 失败: " + err.Error()
		logger.Error("benchmark: " + r.initErr)
		return r
	}
	cfg, err := config.LoadBytes(rawCfg, sk)
	if err != nil {
		r.initErr = "解析 config 失败: " + err.Error()
		logger.Error("benchmark: " + r.initErr)
		return r
	}
	r.cfg = cfg

	lib, err := prompts.LoadFS(assetsFS, "assets/prompts")
	if err != nil {
		r.initErr = "加载题库失败: " + err.Error()
		logger.Error("benchmark: " + r.initErr)
		return r
	}
	corpusRaw, err := assetsFS.ReadFile("assets/corpus/chunks.txt")
	if err != nil {
		r.initErr = "读取语料失败: " + err.Error()
		logger.Error("benchmark: " + r.initErr)
		return r
	}
	corpus, err := prompts.LoadCorpusBytes(corpusRaw)
	if err != nil {
		r.initErr = "解析语料失败: " + err.Error()
		logger.Error("benchmark: " + r.initErr)
		return r
	}

	// 每次进程启动生成新 runID（ops-site 无 .run-id 文件 / 不跨重启回灌累计；
	// 历史 bench_requests 行仍持久，/api/recent 可见）。
	r.runID = uuid.NewString()
	cfgJSON, _ := json.Marshal(cfg)
	if err := r.st.UpsertRun(store.Run{ID: r.runID, StartedAt: time.Now().UnixMilli(), ConfigJSON: string(cfgJSON)}); err != nil {
		logger.Warn("benchmark: upsert run failed", "err", err)
	}

	r.agg = metrics.NewAggregator(time.Now)
	r.rec = recorder.New(recorder.Options{
		Store: r.st, Agg: r.agg,
		BatchSize: 50, FlushEvery: 200 * time.Millisecond, QueueSize: 4096,
	})
	r.clients = map[string]*client.Client{}
	for _, m := range cfg.Models {
		r.clients[m.Name] = client.New(client.Config{BaseURL: m.BaseURL, APIKey: m.APIKey, Timeout: m.Timeout})
	}
	r.sched = worker.NewScheduler(r.runID, lib, corpus, r.rec)

	// recorder 是 worker 子系统的数据管道消费者（非周期业务任务，不走 Jobs()）。
	// 随进程生命周期常驻：用 context.Background()，进程退出即止。
	// 代价：无优雅 drain（数据 best-effort，200ms flush 已足够），换取无需外壳传 ctx。
	go r.rec.Run(context.Background())
	r.ready = true
	logger.Info("benchmark ready", "run_id", r.runID, "models", len(cfg.Models))
	return r
}

// findModel 按名查模型配置。
func (r *runner) findModel(name string) (*config.Model, error) {
	if r.cfg == nil {
		return nil, fmt.Errorf("not ready")
	}
	for i := range r.cfg.Models {
		if r.cfg.Models[i].Name == name {
			return &r.cfg.Models[i], nil
		}
	}
	return nil, fmt.Errorf("model not found")
}

// pruneOnce 删除保留期之前的旧请求记录（被 prune job 周期调用）。
func (r *runner) pruneOnce() error {
	if r.st == nil || retainDays <= 0 {
		return nil
	}
	cutoff := time.Now().Add(-time.Duration(retainDays) * 24 * time.Hour).UnixMilli()
	return r.st.PruneBefore(cutoff)
}
