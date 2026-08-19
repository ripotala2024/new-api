// Package errmon 报错监控有状态功能：定时拉业务站错误日志(type=5) → 按合并键归集为报错事件
// → 列表/详情供客服处置。跨站链路复用 logaggr 的 /api/trace（实时查主站，不落库）。
package errmon

// NS 是 errmon 的本地 SQLite 命名空间（data/errmon.db）。
const NS = "errmon"

// Migrations 返回报错日志表 + 报错事件表 DDL（幂等）。
func Migrations() []string {
	return []string{
		// error_log：业务站错误日志本地副本。原始内容完整保留，event_id 标记归属事件。
		// (station_id, src_log_id) 唯一，保证重复拉取幂等。
		`CREATE TABLE IF NOT EXISTS error_log (
			id                  INTEGER PRIMARY KEY AUTOINCREMENT,
			station_id          TEXT    NOT NULL,
			src_log_id          INTEGER NOT NULL,
			created_at          INTEGER NOT NULL,
			ingested_at         INTEGER NOT NULL,
			username            TEXT    NOT NULL DEFAULT '',
			token_id            INTEGER NOT NULL DEFAULT 0,
			token_name          TEXT    NOT NULL DEFAULT '',
			ip                  TEXT    NOT NULL DEFAULT '',
			model_name          TEXT    NOT NULL DEFAULT '',
			channel_id          INTEGER NOT NULL DEFAULT 0,
			channel_name        TEXT    NOT NULL DEFAULT '',
			request_id          TEXT    NOT NULL DEFAULT '',
			upstream_request_id TEXT    NOT NULL DEFAULT '',
			status_code         INTEGER NOT NULL DEFAULT 0,
			content             TEXT    NOT NULL DEFAULT '',
			other               TEXT    NOT NULL DEFAULT '',
			event_id            INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_error_log_src ON error_log(station_id, src_log_id)`,
		`CREATE INDEX IF NOT EXISTS idx_error_log_event ON error_log(event_id, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_error_log_ts ON error_log(created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_error_log_station_ts ON error_log(station_id, created_at)`,

		// error_event：合并后的报错事件，报错列表的一行即一条。
		// 去重类统计（影响用户/令牌/IP 数）不落列，查询时对 error_log 实时 COUNT(DISTINCT)，
		// 避免增量维护去重计数需要额外记「已见集合」。log_count 可直接累加故落列。
		`CREATE TABLE IF NOT EXISTS error_event (
			id            INTEGER PRIMARY KEY AUTOINCREMENT,
			merge_key     TEXT    NOT NULL,
			merge_kind    TEXT    NOT NULL,
			station_id    TEXT    NOT NULL,
			status_code   INTEGER NOT NULL DEFAULT 0,
			channel_id    INTEGER NOT NULL DEFAULT 0,
			channel_name  TEXT    NOT NULL DEFAULT '',
			model_name    TEXT    NOT NULL DEFAULT '',
			username      TEXT    NOT NULL DEFAULT '',
			token_name    TEXT    NOT NULL DEFAULT '',
			first_content TEXT    NOT NULL DEFAULT '',
			first_seen    INTEGER NOT NULL,
			last_seen     INTEGER NOT NULL,
			log_count     INTEGER NOT NULL DEFAULT 0,
			status        TEXT    NOT NULL DEFAULT 'unhandled',
			resolution    TEXT    NOT NULL DEFAULT '',
			handled_by    TEXT    NOT NULL DEFAULT '',
			handled_at    INTEGER NOT NULL DEFAULT 0,
			created_at    INTEGER NOT NULL
		)`,
		// 部分唯一索引：同一合并键最多只能有一个「未处理」事件。
		// 事件处理后自动脱离该索引，同类问题再次发生即可新建独立事件，
		// 无需在应用层加锁即可保证「只归入未处理事件」的语义。
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_event_open ON error_event(merge_key) WHERE status='unhandled'`,
		`CREATE INDEX IF NOT EXISTS idx_event_status ON error_event(status, last_seen)`,
		`CREATE INDEX IF NOT EXISTS idx_event_last_seen ON error_event(last_seen)`,

		// alert_state：事件告警收敛状态，复用 userbalance 同规则（1 → +5min → +30min → 静默）。
		// 事件处置后或用户 Ack 后不再发送；条件消失（事件删除/改回未处理）时删记录即重置。
		`CREATE TABLE IF NOT EXISTS alert_state (
			event_id   INTEGER NOT NULL PRIMARY KEY,
			first_at   INTEGER NOT NULL,
			last_at    INTEGER NOT NULL,
			sent_count INTEGER NOT NULL DEFAULT 0,
			acked      INTEGER NOT NULL DEFAULT 0
		)`,
	}
}
