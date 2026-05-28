package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/QuantumNous/new-api/benchmark/internal/client"
	"github.com/QuantumNous/new-api/benchmark/internal/config"
	"github.com/QuantumNous/new-api/benchmark/internal/metrics"
	"github.com/QuantumNous/new-api/benchmark/internal/prompts"
	"github.com/QuantumNous/new-api/benchmark/internal/recorder"
	"github.com/QuantumNous/new-api/benchmark/internal/server"
	"github.com/QuantumNous/new-api/benchmark/internal/store"
	"github.com/QuantumNous/new-api/benchmark/internal/worker"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

const Version = "0.1.0-dev"

func main() {
	root := &cobra.Command{Use: "benchmark", Short: "OpenAI 压测小应用"}
	root.AddCommand(newRunCmd(), newViewCmd(), newPromptsCmd(), newVersionCmd())
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use: "version", Short: "打印版本",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Println("benchmark", Version)
		},
	}
}

func newRunCmd() *cobra.Command {
	var cfgPath, envPath, promptsDir, corpusPath string
	var autoStart bool
	cmd := &cobra.Command{
		Use:   "run",
		Short: "启动 benchmark 服务（API + UI）",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runServer(cfgPath, envPath, promptsDir, corpusPath, autoStart)
		},
	}
	cmd.Flags().StringVar(&cfgPath, "config", "./benchmark/config.yaml", "配置文件路径")
	cmd.Flags().StringVar(&envPath, "env", "./benchmark/.env", ".env 路径（包含 BENCHMARK_API_KEY）")
	cmd.Flags().StringVar(&promptsDir, "prompts", "./benchmark/prompts", "题库目录")
	cmd.Flags().StringVar(&corpusPath, "corpus", "./benchmark/corpus/chunks.txt", "上下文填充语料")
	cmd.Flags().BoolVar(&autoStart, "auto-start", false, "启动后自动开始所有 model groups")
	return cmd
}

func runServer(cfgPath, envPath, promptsDir, corpusPath string, autoStart bool) error {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	cfg, err := config.Load(cfgPath, envPath)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(cfg.Storage.SQLitePath), 0o755); err != nil {
		return fmt.Errorf("mkdir storage: %w", err)
	}
	st, err := store.Open(cfg.Storage.SQLitePath)
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	defer st.Close()

	lib, err := prompts.LoadDir(promptsDir)
	if err != nil {
		return fmt.Errorf("prompts: %w", err)
	}
	corpus, err := prompts.LoadCorpus(corpusPath)
	if err != nil {
		return fmt.Errorf("corpus: %w", err)
	}

	runID, runIsNew, err := loadOrCreateRunID(filepath.Join(filepath.Dir(cfg.Storage.SQLitePath), ".run-id"))
	if err != nil {
		return fmt.Errorf("run id: %w", err)
	}
	cfgJSON, _ := json.Marshal(cfg)
	if runIsNew {
		if err := st.UpsertRun(store.Run{ID: runID, StartedAt: time.Now().UnixMilli(), ConfigJSON: string(cfgJSON)}); err != nil {
			return fmt.Errorf("upsert run: %w", err)
		}
	}

	agg := metrics.NewAggregator(time.Now)
	if !runIsNew {
		// 同一个会话跨重启延续：把上次的累计回灌到内存聚合器
		t0 := time.Now()
		n, err := agg.Rehydrate(st, runID)
		if err != nil {
			return fmt.Errorf("rehydrate aggregator: %w", err)
		}
		slog.Info("benchmark rehydrated", "run_id", runID, "events", n, "took", time.Since(t0))
	}
	rec := recorder.New(recorder.Options{
		Store: st, Agg: agg,
		BatchSize: 50, FlushEvery: 200 * time.Millisecond, QueueSize: 4096,
	})

	clients := map[string]*client.Client{}
	for _, m := range cfg.Models {
		clients[m.Name] = client.New(client.Config{BaseURL: m.BaseURL, APIKey: m.APIKey, Timeout: m.Timeout})
	}

	sched := worker.NewScheduler(runID, lib, corpus, rec)

	rootCtx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	go rec.Run(rootCtx)
	go pruneLoop(rootCtx, st, cfg.Storage.RetainDays)

	absCfgPath, err := filepath.Abs(cfgPath)
	if err != nil {
		return fmt.Errorf("resolve config path: %w", err)
	}
	srv := server.New(server.Options{
		Cfg: cfg, Store: st, Rec: rec, Agg: agg, Sched: sched,
		Library: lib, Corpus: corpus, Clients: clients, RunID: runID,
		CfgPath:  absCfgPath,
		UIAssets: server.UIAssets(),
	})
	httpSrv := &http.Server{Addr: cfg.HTTP.Addr, Handler: srv.Routes()}

	if autoStart {
		for _, m := range cfg.Models {
			sched.Start(rootCtx, m, clients[m.Name])
		}
	}

	go func() {
		slog.Info("benchmark serving", "addr", cfg.HTTP.Addr, "run_id", runID, "models", len(cfg.Models))
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("http server", "err", err)
		}
	}()

	<-rootCtx.Done()
	slog.Info("shutting down")

	sched.StopAll()

	shutdownCtx, c2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer c2()
	_ = httpSrv.Shutdown(shutdownCtx)

	stopped := time.Now().UnixMilli()
	_ = st.UpsertRun(store.Run{ID: runID, StartedAt: time.Now().UnixMilli(), StoppedAt: &stopped, ConfigJSON: string(cfgJSON)})
	return nil
}

// loadOrCreateRunID 从 path 加载 run_id；不存在则生成一个新的并写入。
// 返回 (id, isNew, err)：isNew=true 表示这是首次运行（需要 UpsertRun 起始记录）；
// false 表示沿用上次会话，调用方应回灌历史累计。
func loadOrCreateRunID(path string) (string, bool, error) {
	if data, err := os.ReadFile(path); err == nil {
		id := string(bytes.TrimSpace(data))
		if id != "" {
			return id, false, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", false, fmt.Errorf("read %s: %w", path, err)
	}
	id := uuid.NewString()
	if err := os.WriteFile(path, []byte(id+"\n"), 0o644); err != nil {
		return "", false, fmt.Errorf("write %s: %w", path, err)
	}
	return id, true, nil
}

func pruneLoop(ctx context.Context, st *store.Store, retainDays int) {
	if retainDays <= 0 {
		return
	}
	t := time.NewTicker(1 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			cutoff := time.Now().Add(-time.Duration(retainDays) * 24 * time.Hour).UnixMilli()
			if err := st.PruneBefore(cutoff); err != nil {
				slog.Error("prune", "err", err)
			}
		}
	}
}
