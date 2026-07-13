package datasource

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// migrateUpstream 搬运旧 balance.db 的 balance_target/balance_history/balance_daily 三表进新库。
// SK 明文经 dst.CreateUpstream 加密落库；history/daily 按 oldID→newID 映射改写 target_id。
// 失败仅记录日志，不返回 error，也不给旧库改名（保留明文 SK 作唯一回滚源）。
func migrateUpstream(dataDir string, dst *datasourcestore.Store, logger *slog.Logger) {
	ctx := context.Background()
	oldPath := legacyPath(dataDir, "balance")
	existing, err := dst.ListAllUpstream(ctx)
	if err != nil {
		logger.Error("datasource migrate: check ds_upstream_targets failed", "err", err)
		return
	}
	if shouldSkipLegacy(oldPath, len(existing) == 0) {
		return
	}

	old, err := sql.Open("sqlite", oldPath)
	if err != nil {
		logger.Error("datasource migrate: open legacy balance.db failed", "err", err)
		return
	}
	var idMap map[int64]int64
	txErr := dst.WithTx(func(tx *sql.Tx) error {
		var err error
		idMap, err = copyUpstreamTargets(ctx, old, tx, dst)
		if err != nil {
			return fmt.Errorf("copy balance_target: %w", err)
		}
		if err := copyUpstreamHistory(ctx, old, tx, dst, idMap); err != nil {
			return fmt.Errorf("copy balance_history: %w", err)
		}
		if err := copyUpstreamDaily(ctx, old, tx, dst, idMap); err != nil {
			return fmt.Errorf("copy balance_daily: %w", err)
		}
		return nil
	})
	if txErr != nil {
		logger.Error("datasource migrate: copy upstream data failed", "err", txErr)
		_ = old.Close()
		return
	}
	if err := finishLegacy(old, oldPath); err != nil {
		logger.Error("datasource migrate: rename legacy balance.db failed", "err", err)
		return
	}
	logger.Info("datasource migrate: upstream targets done", "count", len(idMap))
}

// copyUpstreamTargets 逐行读取旧 balance_target（明文 sk），经 dst.CreateUpstreamTx 加密写入新库（tx 内），
// 返回 oldID→newID 映射（供 history/daily 改写外键）。
func copyUpstreamTargets(ctx context.Context, old *sql.DB, tx *sql.Tx, dst *datasourcestore.Store) (map[int64]int64, error) {
	rows, err := old.Query(`SELECT id,name,base_url,sk,threshold,enabled,created_at,user_id,contact_type,contact,invoice_type FROM balance_target`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	idMap := map[int64]int64{}
	for rows.Next() {
		var oldID int64
		var t datasourcestore.UpstreamTarget
		var enabled int
		var name, baseURL, sk, contactType, contact, invoiceType sql.NullString
		if err := rows.Scan(&oldID, &name, &baseURL, &sk, &t.Threshold, &enabled, &t.CreatedAt,
			&t.UserID, &contactType, &contact, &invoiceType); err != nil {
			return nil, err
		}
		t.Name, t.BaseURL, t.SK = name.String, baseURL.String, sk.String
		t.ContactType, t.Contact, t.InvoiceType = contactType.String, contact.String, invoiceType.String
		t.Enabled = enabled != 0
		newID, err := dst.CreateUpstreamTx(ctx, tx, t)
		if err != nil {
			return nil, err
		}
		if err := dst.UpsertMonitorConfigTx(ctx, tx, datasourcestore.MonitorConfig{
			TargetID: newID, Threshold: t.Threshold, ContactType: t.ContactType,
			Contact: t.Contact, InvoiceType: t.InvoiceType,
		}); err != nil {
			return nil, err
		}
		idMap[oldID] = newID
	}
	return idMap, rows.Err()
}

// copyUpstreamHistory 搬运 balance_history（tx 内），target_id 按 idMap 改写为新主键；映射缺失的行跳过。
func copyUpstreamHistory(ctx context.Context, old *sql.DB, tx *sql.Tx, dst *datasourcestore.Store, idMap map[int64]int64) error {
	rows, err := old.Query(`SELECT target_id,balance,ok,err_msg,checked_at FROM balance_history`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var oldTargetID int64
		var p datasourcestore.UpstreamHistory
		var ok int
		var errMsg sql.NullString
		if err := rows.Scan(&oldTargetID, &p.Balance, &ok, &errMsg, &p.CheckedAt); err != nil {
			return err
		}
		newID, found := idMap[oldTargetID]
		if !found {
			continue
		}
		p.OK, p.TargetID, p.ErrMsg = ok != 0, newID, errMsg.String
		if err := dst.InsertUpstreamHistoryTx(ctx, tx, p); err != nil {
			return err
		}
	}
	return rows.Err()
}

// copyUpstreamDaily 搬运 balance_daily（tx 内），target_id 按 idMap 改写为新主键；映射缺失的行跳过。
func copyUpstreamDaily(ctx context.Context, old *sql.DB, tx *sql.Tx, dst *datasourcestore.Store, idMap map[int64]int64) error {
	rows, err := old.Query(`SELECT target_id,date,open_balance,close_balance,consumed,recharged,min_balance FROM balance_daily`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var oldTargetID int64
		var date sql.NullString
		var open, close_, consumed, recharged, min float64
		if err := rows.Scan(&oldTargetID, &date, &open, &close_, &consumed, &recharged, &min); err != nil {
			return err
		}
		newID, found := idMap[oldTargetID]
		if !found {
			continue
		}
		if err := dst.UpsertUpstreamDailyTx(ctx, tx, newID, date.String, open, close_, consumed, recharged, min); err != nil {
			return err
		}
	}
	return rows.Err()
}
