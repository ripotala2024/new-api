// Package datasource 的一次性迁移：把旧三个 SQLite 库（station.db/balance.db/portal.db）的存量数据
// 搬进统一的 datasourcestore（datasource.db）。旧库迁移成功后改名为 <name>.db.migrated.bak 保留，
// 作为回滚源永不删除。
package datasource

import (
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	_ "github.com/glebarez/go-sqlite" // 注册纯 Go sqlite driver（名为 "sqlite"）

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// Migrate 是启动一次性迁移入口。对运营站点/上游站点/关联系统三类数据源分别判断是否需要迁移。
// 运营站点迁移失败致命（return error）；上游/关联迁移失败仅记录日志，不阻塞启动。
func Migrate(dataDir string, dst *datasourcestore.Store, secret []byte, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.Default()
	}
	if err := migrateOperate(dataDir, dst, logger); err != nil {
		return fmt.Errorf("migrate operate stations: %w", err)
	}
	migrateUpstream(dataDir, dst, logger)
	migrateLinked(dataDir, dst, logger)
	return nil
}

// legacyPath 拼出旧库文件路径 <dataDir>/<name>.db。
func legacyPath(dataDir, name string) string {
	return filepath.Join(dataDir, name+".db")
}

// shouldSkipLegacy 判断某类迁移是否应跳过：目标表非空，或旧库文件不存在，或已有 .migrated.bak。
func shouldSkipLegacy(oldPath string, targetEmpty bool) bool {
	if !targetEmpty {
		return true
	}
	if _, err := os.Stat(oldPath); os.IsNotExist(err) {
		return true
	}
	if _, err := os.Stat(oldPath + ".migrated.bak"); err == nil {
		return true
	}
	return false
}

// finishLegacy 关闭旧库句柄后改名为 .migrated.bak（关句柄避免文件占用）。
func finishLegacy(db *sql.DB, oldPath string) error {
	if err := db.Close(); err != nil {
		return err
	}
	return os.Rename(oldPath, oldPath+".migrated.bak")
}
