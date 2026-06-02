package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/config"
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
		var executor schemaassert.SqlExecutor = client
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

		// 4. router 装配
		router := server.NewRouter(cfg)
		log.Printf("[ops-site] router ready")

		// 5. 监听
		addr := fmt.Sprintf(":%d", cfg.Port)
		log.Printf("[ops-site] listening on %s", addr)
		if err := router.Run(addr); err != nil {
			return fmt.Errorf("failed to start server: %w", err)
		}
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
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
