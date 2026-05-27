package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/QuantumNous/new-api/benchmark/internal/server"
	"github.com/QuantumNous/new-api/benchmark/internal/store"
	"github.com/spf13/cobra"
)

func newViewCmd() *cobra.Command {
	var dbPath, addr string
	c := &cobra.Command{
		Use:   "view",
		Short: "只读查看历史 SQLite（仅 /api/recent 与 UI 历史视图）",
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := store.Open(dbPath)
			if err != nil {
				return fmt.Errorf("store: %w", err)
			}
			defer st.Close()

			srv := server.New(server.Options{
				Store:    st,
				RunID:    "history",
				UIAssets: server.UIAssets(),
			})
			httpSrv := &http.Server{Addr: addr, Handler: srv.Routes()}

			ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
			defer cancel()

			go func() {
				slog.Info("benchmark view serving", "addr", addr, "db", dbPath)
				if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
					slog.Error("http server", "err", err)
				}
			}()

			<-ctx.Done()
			shutCtx, c2 := context.WithTimeout(context.Background(), 3*time.Second)
			defer c2()
			_ = httpSrv.Shutdown(shutCtx)
			return nil
		},
	}
	c.Flags().StringVar(&dbPath, "db", "./benchmark/data/bench.sqlite", "SQLite 路径")
	c.Flags().StringVar(&addr, "http-addr", ":8765", "HTTP 监听地址")
	return c
}
