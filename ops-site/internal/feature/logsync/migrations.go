// Package logsync 日志同步功能：按配置的同步规则，定时把源站日志拉取并归档写入目标站。
//
// 读侧走官方 GET /api/log/（upstream.LogList），写侧走 POST /api/log/batch
// （upstream.LogBatchInsert，按 (site, request_id) 幂等）。
// 本地库只存同步规则与游标，不存日志副本——日志的真源始终是目标站。
package logsync

// NS 是 logsync 的本地 SQLite 命名空间（data/logsync.db）。
const NS = "logsync"

// Migrations 返回同步规则表 DDL（幂等）。
func Migrations() []string {
	return []string{
		// logsync_rule：一条规则 = 一个「源站 → 目标站」的日志同步通道。
		// cursor_sec 是已同步到的 created_at 位点，推进逻辑见 sync_job.go。
		// last_* 字段仅用于 UI 回显运行状态，不参与同步判定。
		`CREATE TABLE IF NOT EXISTS logsync_rule (
			id           INTEGER PRIMARY KEY AUTOINCREMENT,
			name         TEXT    NOT NULL DEFAULT '',
			src_station  TEXT    NOT NULL,
			dst_station  TEXT    NOT NULL,
			log_type     INTEGER NOT NULL DEFAULT 0,
			enabled      INTEGER NOT NULL DEFAULT 1,
			cursor_sec   INTEGER NOT NULL DEFAULT 0,
			last_run_at  INTEGER NOT NULL DEFAULT 0,
			last_status  TEXT    NOT NULL DEFAULT '',
			last_error   TEXT    NOT NULL DEFAULT '',
			synced_total INTEGER NOT NULL DEFAULT 0,
			created_at   INTEGER NOT NULL DEFAULT 0,
			updated_at   INTEGER NOT NULL DEFAULT 0
		)`,
		// 同一「源站→目标站→日志类型」只允许一条规则：
		// 两条同向规则会各自持有游标并重复投递同一批日志，
		// 虽有目标站幂等兜底不会写重，但会白跑一倍请求量且游标语义混乱。
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_logsync_rule_route
			ON logsync_rule(src_station, dst_station, log_type)`,
		`CREATE INDEX IF NOT EXISTS idx_logsync_rule_enabled ON logsync_rule(enabled)`,
	}
}
