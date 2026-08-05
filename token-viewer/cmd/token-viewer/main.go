package main

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/mattn/go-sqlite3"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
	"github.com/QuantumNous/new-api/token-viewer/internal/feature/viewer"
	"github.com/QuantumNous/new-api/token-viewer/internal/shell"
)

// Config 是 token-viewer 的配置。
type Config struct {
	SecretKey       string
	Port            string
	DataDir         string
	DingTalkWebhook string
	DingTalkSecret  string
}

func loadConfig() (*Config, error) {
	secretKey := os.Getenv("OPS_SECRET_KEY")
	if len(secretKey) < 32 {
		return nil, fmt.Errorf("OPS_SECRET_KEY must be >= 32 bytes, got %d", len(secretKey))
	}

	port := os.Getenv("OPS_SITE_PORT")
	if port == "" {
		port = "3003"
	}

	dataDir := os.Getenv("OPS_DATA_DIR")
	if dataDir == "" {
		dataDir = "./data"
	}

	return &Config{
		SecretKey:       secretKey,
		Port:            port,
		DataDir:         dataDir,
		DingTalkWebhook: os.Getenv("OPS_DINGTALK_WEBHOOK"),
		DingTalkSecret:  os.Getenv("OPS_DINGTALK_SECRET"),
	}, nil
}

func main() {
	// 1. 加载配置
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "配置加载失败: %v\n", err)
		os.Exit(1)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	// 2. 初始化数据源存储（复用 ops-site 的 datasource DB）
	dsDB, err := sql.Open("sqlite", cfg.DataDir+"/datasource.db")
	if err != nil {
		logger.Error("打开 datasource.db 失败", "error", err)
		os.Exit(1)
	}
	defer dsDB.Close()

	dsStore := datasourcestore.NewStationStore(dsDB, cfg.SecretKey)

	// 3. 构建 station registry（从 ops-site 的数据源读取）
	reg := station.NewRegistry(logger)
	if err := reg.LoadFromDB(context.Background(), dsStore); err != nil {
		logger.Error("加载站点注册表失败", "error", err)
		os.Exit(1)
	}

	// 4. 构建 upstream 工厂
	upstreamFactory := func(stationID string) upstream.Upstream {
		s := reg.Get(stationID)
		if s == nil {
			return nil
		}
		return upstream.New(s.BaseURL, s.SK)
	}

	// 5. 构建 notify
	ding := notify.NewDingTalk(cfg.DingTalkWebhook, cfg.DingTalkSecret, logger)

	// 6. 注册 viewer feature
	mux := http.NewServeMux()
	viewerFeature := viewer.NewFeature()
	deps := shell.Deps{
		Stations: reg,
		Upstream: upstreamFactory,
		Notify:   ding,
		Logger:   logger,
	}

	// 挂载路由
	prefix := "/"
	viewerFeature.Mount(&shell.PrefixRouter{Mux: mux, Prefix: prefix}, deps)

	// 7. 启动 HTTP 服务
	port := cfg.Port
	if port == "" {
		port = "3003"
	}
	srv := &http.Server{
		Addr:    ":" + port,
		Handler: mux,
	}

	go func() {
		logger.Info("token-viewer 启动", "port", port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("HTTP 服务异常退出", "error", err)
			os.Exit(1)
		}
	}()

	// 8. 优雅关闭
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info("正在关闭服务...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		logger.Error("关闭失败", "error", err)
	}
	logger.Info("服务已停止")
}
