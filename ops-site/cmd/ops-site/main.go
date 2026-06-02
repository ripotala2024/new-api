package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/schemaassert"
	"github.com/QuantumNous/new-api/ops-site/internal/server"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("[ops-site] failed to load config: %v", err)
	}
	log.Printf("[ops-site] config loaded (mode=%s, port=%d)", cfg.Mode, cfg.Port)

	// 1. 自有 SQLite 打开 + 顺序执行 baseline 迁移
	db, err := opsdb.Open(cfg)
	if err != nil {
		log.Fatalf("[ops-site] opsdb open failed: %v", err)
	}
	applied, err := opsdb.Migrate(db, opsdb.MigrationsFS)
	if err != nil {
		log.Fatalf("[ops-site] opsdb migrate failed: %v", err)
	}
	log.Printf("[ops-site] opsdb opened (path=%s, applied=%d)", cfg.DBPath, applied)

	// 2. schemaassert：dev 模式允许 skip，prod 模式硬约束 executor 必须就绪
	// TODO(Story 0.3): wire sqlexecclient as schemaassert.SqlExecutor
	var executor schemaassert.SqlExecutor // = nil for now
	if cfg.Mode == "prod" && executor == nil {
		log.Fatalf("[schema-assert-error] sql_executor must be wired in prod mode (story 0.3 not yet integrated)")
	}
	diffs, err := schemaassert.Assert(context.Background(), executor, schemaassert.MainstationSpecs)
	switch {
	case err != nil:
		log.Printf("[schema-assert-error] %v", err)
		os.Exit(1)
	case executor == nil:
		log.Printf("[schema-assert] skipped: sql_executor not yet available (story 0.3)")
	case len(diffs) == 0:
		log.Printf("[schema-assert] 0 drifts")
	default:
		// 分页打印 + 退出（AC-3）
		if _, perr := schemaassert.PrintDiffs(diffs, 0); perr != nil {
			log.Printf("[schema-assert-error] print diffs: %v", perr)
		}
		log.Printf("[schema-assert] %d drifts (fail-fast)", len(diffs))
		os.Exit(1)
	}

	// 3. router 装配
	router := server.NewRouter(cfg)
	log.Printf("[ops-site] router ready")

	// 4. 监听
	addr := fmt.Sprintf(":%d", cfg.Port)
	log.Printf("[ops-site] listening on %s", addr)
	if err := router.Run(addr); err != nil {
		log.Fatalf("[ops-site] failed to start server: %v", err)
	}
}
