package opsdb

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Open 打开（或创建）ops-site 自有 SQLite 数据库。
// 不执行任何迁移；调用方需要紧接着调 Migrate(db, MigrationsFS)。
func Open(cfg *config.Config) (*gorm.DB, error) {
	if cfg.DBPath == "" {
		return nil, fmt.Errorf("opsdb: cfg.DBPath is empty")
	}
	dsn := filepath.Clean(cfg.DBPath)
	if dir := filepath.Dir(dsn); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("opsdb: create parent dir %s: %w", dir, err)
		}
	}
	logLevel := logger.Warn
	if cfg.Mode == "dev" {
		logLevel = logger.Info
	}
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logLevel),
	})
	if err != nil {
		return nil, fmt.Errorf("opsdb: open sqlite at %s: %w", dsn, err)
	}
	return db, nil
}
