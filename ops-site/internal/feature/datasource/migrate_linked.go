package datasource

import (
	"database/sql"
	"log/slog"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// migrateLinked 搬运旧 portal.db 的 portal_sites 表进 ds_linked_sites（无凭据，明文书签）。
// 失败仅记录日志，不返回 error，也不给旧库改名。
func migrateLinked(dataDir string, dst *datasourcestore.Store, logger *slog.Logger) {
	oldPath := legacyPath(dataDir, "portal")
	existing, err := dst.ListLinked("linked")
	if err != nil {
		logger.Error("datasource migrate: check ds_linked_sites failed", "err", err)
		return
	}
	if shouldSkipLegacy(oldPath, len(existing) == 0) {
		return
	}

	old, err := sql.Open("sqlite", oldPath)
	if err != nil {
		logger.Error("datasource migrate: open legacy portal.db failed", "err", err)
		return
	}
	if err := dst.WithTx(func(tx *sql.Tx) error { return copyLinkedRows(old, tx, dst) }); err != nil {
		logger.Error("datasource migrate: copy portal_sites failed", "err", err)
		_ = old.Close()
		return
	}
	if err := finishLegacy(old, oldPath); err != nil {
		logger.Error("datasource migrate: rename legacy portal.db failed", "err", err)
		return
	}
	logger.Info("datasource migrate: linked sites done")
}

// copyLinkedRows 逐行读取旧 portal_sites 并插入新库，全部行绑定在同一个 tx 内，
// 中途任一行失败即返回 error 由调用方 rollback。
func copyLinkedRows(old *sql.DB, tx *sql.Tx, dst *datasourcestore.Store) error {
	rows, err := old.Query(`SELECT id,name,url,icon,sort FROM portal_sites`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var site datasourcestore.LinkedSite
		var name, url, icon sql.NullString
		if err := rows.Scan(&site.ID, &name, &url, &icon, &site.Sort); err != nil {
			return err
		}
		site.Name, site.URL, site.Icon = name.String, url.String, icon.String
		site.Enabled = true       // 旧数据统一视为上线
		site.Category = "linked"  // 旧 portal 数据全部归入关联系统
		if _, err := dst.CreateLinkedTx(tx, site); err != nil {
			return err
		}
	}
	return rows.Err()
}
