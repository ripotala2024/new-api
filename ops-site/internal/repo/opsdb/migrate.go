package opsdb

import (
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
)

// schemaMigration 元表行；列名固定为 schema_migrations。
type schemaMigration struct {
	Id        int64     `gorm:"primaryKey;autoIncrement"`
	Filename  string    `gorm:"uniqueIndex;not null"`
	AppliedAt time.Time `gorm:"not null"`
}

func (schemaMigration) TableName() string { return "schema_migrations" }

// Migrate 顺序执行 fsys 中所有 migrations/*.sql 文件，已 applied 的跳过，
// 整个 batch 在事务内完成。schema_migrations 元表本身由本函数 bootstrap 创建，
// 不放在 baseline.sql 内（避免 baseline 自管理 baseline 的循环依赖）。
//
// 单文件失败 → 事务回滚 + 返回 fmt.Errorf("migration %s failed: %w", file, err)。
func Migrate(db *gorm.DB, fsys fs.FS) (applied int, err error) {
	// 1. bootstrap schema_migrations 元表
	if err := db.Exec(
		`CREATE TABLE IF NOT EXISTS schema_migrations (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			filename TEXT NOT NULL UNIQUE,
			applied_at DATETIME NOT NULL
		)`,
	).Error; err != nil {
		return 0, fmt.Errorf("opsdb: bootstrap schema_migrations: %w", err)
	}

	// 2. 收集 migrations/*.sql 文件名并升序排序
	entries, err := fs.ReadDir(fsys, "migrations")
	if err != nil {
		return 0, fmt.Errorf("opsdb: read migrations dir: %w", err)
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)

	// 3. 已 applied 集合
	var rows []schemaMigration
	if err := db.Find(&rows).Error; err != nil {
		return 0, fmt.Errorf("opsdb: load applied migrations: %w", err)
	}
	appliedSet := make(map[string]struct{}, len(rows))
	for _, r := range rows {
		appliedSet[r.Filename] = struct{}{}
	}

	// 4. 在单一事务内执行剩余文件
	err = db.Transaction(func(tx *gorm.DB) error {
		for _, f := range files {
			if _, done := appliedSet[f]; done {
				continue
			}
			content, err := fs.ReadFile(fsys, "migrations/"+f)
			if err != nil {
				return fmt.Errorf("migration %s failed: %w", f, err)
			}
			if err := tx.Exec(string(content)).Error; err != nil {
				return fmt.Errorf("migration %s failed: %w", f, err)
			}
			if err := tx.Create(&schemaMigration{
				Filename:  f,
				AppliedAt: time.Now().UTC(),
			}).Error; err != nil {
				return fmt.Errorf("migration %s failed: %w", f, err)
			}
			applied++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return applied, nil
}
