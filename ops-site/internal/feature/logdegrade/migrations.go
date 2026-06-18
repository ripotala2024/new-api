// Package logdegrade 日志降级有状态功能：拉主站错误日志(type=5) → 规则评估 → 命中告警/自动禁用渠道。
// 数据源为被动拉日志(report.error_logs_recent)，非主动探活；禁用渠道复用 upstream.DisableChannel。
package logdegrade

// NS 是 logdegrade 的本地 SQLite 命名空间（data/logdegrade.db）。
const NS = "logdegrade"

// Migrations 返回规则表 + 事件表 DDL（幂等）。
func Migrations() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS degradation_rule (
			id           INTEGER PRIMARY KEY AUTOINCREMENT,
			name         TEXT    NOT NULL,
			type         TEXT    NOT NULL,             -- consecutive_fail | window_fail_count
			channel_id   INTEGER NOT NULL DEFAULT 0,   -- 0=全部渠道
			fail_count   INTEGER NOT NULL DEFAULT 0,   -- consecutive_fail 用
			window_sec   INTEGER NOT NULL DEFAULT 0,   -- window_fail_count 用
			window_count INTEGER NOT NULL DEFAULT 0,   -- window_fail_count 用
			action       TEXT    NOT NULL DEFAULT 'alert', -- disable | alert | noop
			enabled      INTEGER NOT NULL DEFAULT 1,
			created_at   INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS degrade_event (
			id           INTEGER PRIMARY KEY AUTOINCREMENT,
			rule_id      INTEGER NOT NULL,
			rule_name    TEXT    NOT NULL,
			channel_id   INTEGER NOT NULL,
			action       TEXT    NOT NULL,
			threshold    INTEGER NOT NULL,
			actual_value INTEGER NOT NULL,
			detail_json  TEXT,
			created_at   INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_degrade_event_ts ON degrade_event(created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_degrade_event_channel ON degrade_event(channel_id, created_at)`,

		// 增强规则字段（错误码精确匹配 + content 正则 + 优先级）。
		// 三库兼容：均用 ADD COLUMN ... DEFAULT，不用 ALTER COLUMN；
		// 旧库重复执行的 "duplicate column" 由 localstore 迁移执行器幂等容忍。
		`ALTER TABLE degradation_rule ADD COLUMN status_codes  TEXT    NOT NULL DEFAULT ''`,
		`ALTER TABLE degradation_rule ADD COLUMN message_regex TEXT    NOT NULL DEFAULT ''`,
		`ALTER TABLE degradation_rule ADD COLUMN priority      INTEGER NOT NULL DEFAULT 100`,
	}
}
