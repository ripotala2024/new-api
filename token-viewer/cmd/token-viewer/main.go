// Command token-viewer 是用户令牌自助查询站。
//
// 用户以自己的 API 令牌登录，查看余额、调用次数与日志。取数口径对齐 ops-site
// 的日志归集（官方 /api/log/ 与 /api/log/stat），但本项目完全自持配置，
// 与 ops-site 无代码或数据库耦合。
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

	"github.com/QuantumNous/new-api/token-viewer/internal/config"
	"github.com/QuantumNous/new-api/token-viewer/internal/feature/viewer"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "启动失败:", err)
		os.Exit(1)
	}
}

func run() error {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	for _, s := range cfg.Stations {
		logger.Info("已加载站点", "id", s.ID, "name", s.Name, "base_url", s.BaseURL, "uid", s.UID)
	}

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           viewer.New(cfg.Stations, logger).Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("token-viewer listening", "port", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-errCh:
		return err
	case <-stop:
	}

	logger.Info("正在关闭…")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(ctx)
}
