package datasource

import (
	"database/sql"
	"fmt"
	"log/slog"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// migrateOperate 搬运旧 station.db 的 stations 表进 ds_operate_stations。
// SK 已是加密 BLOB，原样搬密文，不解密不重加密。失败即返回 error（致命，调用方 fail fast）。
func migrateOperate(dataDir string, dst *datasourcestore.Store, logger *slog.Logger) error {
	oldPath := legacyPath(dataDir, "station")
	existing, err := dst.ListOperate()
	if err != nil {
		return fmt.Errorf("check ds_operate_stations: %w", err)
	}
	if shouldSkipLegacy(oldPath, len(existing) == 0) {
		return nil
	}

	old, err := sql.Open("sqlite", oldPath)
	if err != nil {
		return fmt.Errorf("open legacy station.db: %w", err)
	}
	if err := dst.WithTx(func(tx *sql.Tx) error { return copyOperateRows(old, tx, dst) }); err != nil {
		_ = old.Close()
		return err
	}
	if err := finishLegacy(old, oldPath); err != nil {
		return fmt.Errorf("rename legacy station.db: %w", err)
	}
	logger.Info("datasource migrate: operate stations done")
	return nil
}

// copyOperateRows 逐行读取旧 stations 表并原样插入密文到新库，全部行绑定在同一个 tx 内，
// 中途任一行失败即返回 error 由调用方 rollback（保证目标表要么全空要么全量迁完）。
func copyOperateRows(old *sql.DB, tx *sql.Tx, dst *datasourcestore.Store) error {
	rows, err := old.Query(`SELECT id,name,base_url,uid,sk_cipher,sk_nonce,is_default,sort FROM stations`)
	if err != nil {
		return fmt.Errorf("query legacy stations: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var rec datasourcestore.OperateRecord
		var name, baseURL sql.NullString
		var cipher, nonce []byte
		var isDef int
		if err := rows.Scan(&rec.ID, &name, &baseURL, &rec.UID, &cipher, &nonce, &isDef, &rec.Sort); err != nil {
			return fmt.Errorf("scan legacy station row: %w", err)
		}
		rec.Name, rec.BaseURL, rec.IsDefault = name.String, baseURL.String, isDef == 1
		if err := dst.InsertOperateCiphertextTx(tx, rec, cipher, nonce); err != nil {
			return fmt.Errorf("insert operate station %q: %w", rec.ID, err)
		}
	}
	return rows.Err()
}
