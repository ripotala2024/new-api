// Package balance 余额监控有状态功能：本地三表 + 5min 采集 job + 日聚合 job + 阈值告警。
package balance

// NS 是 balance 的本地 SQLite 命名空间（data/balance.db）。
const NS = "balance"

// Migrations 返回 balance 三表 DDL（幂等）。外壳 localstore 在 LocalDB(NS) 首开时执行。
// balance_target 替代 legacy 的 upstream_station+balance_threshold 双表，threshold 内联单列。
func Migrations() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS balance_target (
			id           INTEGER PRIMARY KEY AUTOINCREMENT,
			name         TEXT    NOT NULL,
			base_url     TEXT    NOT NULL,
			sk           TEXT    NOT NULL,
			threshold    REAL    NOT NULL DEFAULT 0,
			enabled      INTEGER NOT NULL DEFAULT 1,
			created_at   INTEGER NOT NULL,
			user_id      INTEGER NOT NULL DEFAULT 0,
			contact_type TEXT    NOT NULL DEFAULT '',
			contact      TEXT    NOT NULL DEFAULT '',
			invoice_type TEXT    NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS balance_history (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			target_id  INTEGER NOT NULL,
			balance    REAL    NOT NULL,
			ok         INTEGER NOT NULL DEFAULT 1,
			err_msg    TEXT,
			checked_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_balance_history_target_ts
			ON balance_history(target_id, checked_at)`,
		`CREATE TABLE IF NOT EXISTS balance_daily (
			id            INTEGER PRIMARY KEY AUTOINCREMENT,
			target_id     INTEGER NOT NULL,
			date          TEXT    NOT NULL,
			open_balance  REAL    NOT NULL,
			close_balance REAL    NOT NULL,
			consumed      REAL    NOT NULL DEFAULT 0,
			recharged     REAL    NOT NULL DEFAULT 0,
			min_balance   REAL    NOT NULL,
			UNIQUE(target_id, date)
		)`,
	}
}
