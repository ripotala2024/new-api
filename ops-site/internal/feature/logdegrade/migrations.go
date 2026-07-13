// Package logdegrade 日志降级有状态功能：拉主站错误日志(type=5) → 规则评估 → 命中告警/自动禁用渠道。
// 数据源为被动拉日志(GET /api/log/?type=5)，非主动探活；禁用渠道复用 upstream.DisableChannel。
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

		// 实时失败率 + 站点白名单增强列（三库兼容 ADD COLUMN DEFAULT，旧库重复由执行器幂等容忍）。
		`ALTER TABLE degradation_rule ADD COLUMN station_id      TEXT    NOT NULL DEFAULT ''`,
		`ALTER TABLE degradation_rule ADD COLUMN channel_ids     TEXT    NOT NULL DEFAULT ''`,
		`ALTER TABLE degradation_rule ADD COLUMN min_samples     INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE degradation_rule ADD COLUMN fail_rate_bp    INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE degradation_rule ADD COLUMN recover_enabled INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE degradation_rule ADD COLUMN recover_windows INTEGER NOT NULL DEFAULT 2`,
		// 事件表加站点与事件类型列。
		`ALTER TABLE degrade_event ADD COLUMN station_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE degrade_event ADD COLUMN kind       TEXT NOT NULL DEFAULT 'degrade'`,
		// 恢复状态机表。
		`CREATE TABLE IF NOT EXISTS degrade_state (
			rule_id         INTEGER NOT NULL,
			station_id      TEXT    NOT NULL DEFAULT '',
			channel_id      INTEGER NOT NULL,
			state           TEXT    NOT NULL DEFAULT 'degraded',
			healthy_windows INTEGER NOT NULL DEFAULT 0,
			degraded_at     INTEGER NOT NULL,
			updated_at      INTEGER NOT NULL,
			PRIMARY KEY (rule_id, station_id, channel_id)
		)`,
	}
}

