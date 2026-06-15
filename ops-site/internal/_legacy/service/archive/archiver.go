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

// archiveTable 按 rowid 分批（C12 修复）：
// 1) 每批 SELECT rowid 最多 1000 条
// 2) INSERT OR IGNORE ... SELECT <显式列名> ... WHERE rowid IN (?)
// 3) DELETE ... WHERE rowid IN (?)
// 4) 每批独立短事务，降低锁表时间（避免 90 天 50 万行时锁 5-10s）
func (a *Archiver) archiveTable(ctx context.Context, conn *gorm.DB, t archivableTable, cutoff time.Time) error {
	const batchSize = 1000
	for {
		// Step 1: 选一批 rowid（按 tsCol 筛选 + 按 rowid 排序）
		var rowids []int64
		selectSQL := fmt.Sprintf("SELECT rowid FROM main.%s WHERE %s < ? ORDER BY rowid LIMIT ?", t.name, t.tsCol)
		if err := conn.WithContext(ctx).Raw(selectSQL, cutoff, batchSize).Scan(&rowids).Error; err != nil {
			return fmt.Errorf("select rowid batch: %w", err)
		}
		if len(rowids) == 0 {
			break // 无剩余数据，归档结束
		}

		// Step 2+3: 独立短事务，INSERT + DELETE
		err := conn.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			// INSERT 用显式列名（避免 SELECT * schema 漂移）
			cols := joinCols(t.columns)
			insertSQL := fmt.Sprintf(
				"INSERT OR IGNORE INTO archive.%s (%s) SELECT %s FROM main.%s WHERE rowid IN (?)",
				t.name, cols, cols, t.name,
			)
			if err := tx.Exec(insertSQL, rowids).Error; err != nil {
				return fmt.Errorf("insert: %w", err)
			}

			// DELETE 按 rowid（主键索引，最快）
			deleteSQL := fmt.Sprintf("DELETE FROM main.%s WHERE rowid IN (?)", t.name)
			return tx.Exec(deleteSQL, rowids).Error
		})
		if err != nil {
			return err
		}

		// 最后一批不足 batchSize，结束
		if len(rowids) < batchSize {
			break
		}
	}
	return nil
}

func joinCols(cols []string) string {
	if len(cols) == 0 {
		return "*" // 不应该走到，保底
	}
	var b []byte
	for i, c := range cols {
		if i > 0 {
			b = append(b, ", "...)
		}
		b = append(b, c...)
	}
	return string(b)
}
