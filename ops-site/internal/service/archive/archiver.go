package archive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/migrations"
	_ "github.com/glebarez/go-sqlite"
	"gorm.io/gorm"
)

type Archiver struct {
	db         *gorm.DB
	archiveDir string
	cutoffDays int
	mu         sync.Mutex
}

func NewArchiver(db *gorm.DB, archiveDir string, cutoffDays int) *Archiver {
	if cutoffDays <= 0 {
		cutoffDays = 90
	}
	return &Archiver{db: db, archiveDir: archiveDir, cutoffDays: cutoffDays}
}

func (a *Archiver) Run(ctx context.Context, now time.Time) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	cutoff := now.AddDate(0, 0, -a.cutoffDays)
	archivePath := filepath.Join(a.archiveDir,
		fmt.Sprintf("ops-site-archive-%s.db", now.Format("200601")))

	if err := os.MkdirAll(a.archiveDir, 0o755); err != nil {
		return fmt.Errorf("archive: mkdir %s: %w", a.archiveDir, err)
	}

	existedBefore := false
	if _, err := os.Stat(archivePath); err == nil {
		existedBefore = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("archive: stat db: %w", err)
	}

	if err := initArchiveDB(archivePath); err != nil {
		if !existedBefore {
			_ = os.Remove(archivePath)
		}
		return fmt.Errorf("archive: init db: %w", err)
	}

	var detachErr error
	err := a.db.WithContext(ctx).Connection(func(conn *gorm.DB) error {
		if err := conn.Exec("ATTACH DATABASE ? AS archive", archivePath).Error; err != nil {
			return fmt.Errorf("archive: attach: %w", err)
		}
		defer func() {
			detachErr = conn.Exec("DETACH DATABASE archive").Error
		}()

		for _, t := range archivableTables {
			if err := a.archiveTable(ctx, conn, t, cutoff); err != nil {
				return fmt.Errorf("archive: table %s: %w", t.name, err)
			}
		}
		return nil
	})
	if err != nil && !existedBefore {
		_ = os.Remove(archivePath)
	}
	if err == nil && detachErr != nil {
		if !existedBefore {
			_ = os.Remove(archivePath)
		}
		return fmt.Errorf("archive: detach: %w", detachErr)
	}
	if err != nil && detachErr != nil {
		return errors.Join(err, fmt.Errorf("archive: detach: %w", detachErr))
	}
	return err
}

// initArchiveDB 打开归档库，执行 ArchiveTablesSchemaSQL 建 5 张表（IF NOT EXISTS，幂等）。
func initArchiveDB(path string) error {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec(migrations.ArchiveTablesSchemaSQL)
	return err
}

// archiveTable 在一个 SQLite 事务内：
// 1) INSERT OR IGNORE INTO archive.<t> SELECT * FROM main.<t> WHERE <tsCol> < cutoff
// 2) DELETE FROM main.<t> WHERE <tsCol> < cutoff
// 崩溃在 commit 前 → SQLite 自动回滚；主库未删，重跑幂等。
func (a *Archiver) archiveTable(ctx context.Context, conn *gorm.DB, t archivableTable, cutoff time.Time) error {
	return conn.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		insert := fmt.Sprintf(
			"INSERT OR IGNORE INTO archive.%s SELECT * FROM main.%s WHERE %s < ?",
			t.name, t.name, t.tsCol,
		)
		if err := tx.Exec(insert, cutoff).Error; err != nil {
			return err
		}
		del := fmt.Sprintf("DELETE FROM main.%s WHERE %s < ?", t.name, t.tsCol)
		return tx.Exec(del, cutoff).Error
	})
}
