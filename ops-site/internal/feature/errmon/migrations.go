// Package errmon 报错监控有状态功能：定时拉业务站错误日志(type=5) → 按合并键归集为报错事件
// → 列表/详情供客服处置。跨站链路复用 logaggr 的 /api/trace（实时查主站，不落库）。
package errmon

// NS 是 errmon 的本地 SQLite 命名空间（data/errmon.db）。
const NS = "errmon"

// Migrations 返回报错日志表 + 报错事件表 DDL（幂等）。
func Migrations() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS err_config (
			id INTEGER PRIMARY KEY CHECK(id=1),
			retention_days INTEGER NOT NULL DEFAULT 7
		)`,
		`ALTER TABLE err_config ADD COLUMN retention_days INTEGER NOT NULL DEFAULT 7`,
		`INSERT OR IGNORE INTO err_config(id) VALUES(1)`,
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
			event_id            INTEGER NOT NULL DEFAULT 0,
			-- 以下为日志详情弹窗所需的计费/性能字段，与日志归集的详情保持同一套口径。
			-- log_type 存上游 logs.type（恒为 5=错误，留列是为了详情卡按同一逻辑渲染类型徽标）。
			log_type            INTEGER NOT NULL DEFAULT 0,
			quota               INTEGER NOT NULL DEFAULT 0,
			prompt_tokens       INTEGER NOT NULL DEFAULT 0,
			completion_tokens   INTEGER NOT NULL DEFAULT 0,
			use_time            INTEGER NOT NULL DEFAULT 0,
			is_stream           INTEGER NOT NULL DEFAULT 0,
			user_group          TEXT    NOT NULL DEFAULT ''
		)`,
		// 旧库补列：上面的 CREATE TABLE 只对新库生效，存量库靠这几条 ADD COLUMN。
		// 存量日志这些列为空/0（拉取时未采集），新拉的日志才有值。
		`ALTER TABLE error_log ADD COLUMN log_type INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE error_log ADD COLUMN quota INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE error_log ADD COLUMN prompt_tokens INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE error_log ADD COLUMN completion_tokens INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE error_log ADD COLUMN use_time INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE error_log ADD COLUMN is_stream INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE error_log ADD COLUMN user_group TEXT NOT NULL DEFAULT ''`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_error_log_src ON error_log(station_id, src_log_id)`,
		`CREATE INDEX IF NOT EXISTS idx_error_log_event ON error_log(event_id, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_error_log_ts ON error_log(created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_error_log_station_ts ON error_log(station_id, created_at)`,
		// 按请求 ID 反查所属事件（列表筛选「这个请求属于哪个事件」）。
		`CREATE INDEX IF NOT EXISTS idx_error_log_request ON error_log(request_id)`,
		`CREATE INDEX IF NOT EXISTS idx_error_log_up_request ON error_log(upstream_request_id)`,

		// error_event：合并后的报错事件，报错列表的一行即一条。
		// 去重类统计（影响用户/令牌/IP 数）不落列，查询时对 error_log 实时 COUNT(DISTINCT)，
		// 避免增量维护去重计数需要额外记「已见集合」。log_count 可直接累加故落列。
		`CREATE TABLE IF NOT EXISTS error_event (
			id            INTEGER PRIMARY KEY AUTOINCREMENT,
			merge_key     TEXT    NOT NULL,
			-- merge_kind 已废弃（取消 public/user 分档）。保留列是因为存量库里它是
			-- NOT NULL，SQLite 无法 DROP/ALTER COLUMN；新行恒为空串，迁移语句靠
			-- 非空值认出存量行。
			merge_kind    TEXT    NOT NULL DEFAULT '',
			station_id    TEXT    NOT NULL,
			status_code   INTEGER NOT NULL DEFAULT 0,
			channel_id    INTEGER NOT NULL DEFAULT 0,
			channel_name  TEXT    NOT NULL DEFAULT '',
			model_name    TEXT    NOT NULL DEFAULT '',
			username      TEXT    NOT NULL DEFAULT '',
			token_name    TEXT    NOT NULL DEFAULT '',
			first_content TEXT    NOT NULL DEFAULT '',
			first_request_id          TEXT NOT NULL DEFAULT '',
			first_upstream_request_id TEXT NOT NULL DEFAULT '',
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
		// 首条日志的请求 ID。新库已在上面的 CREATE TABLE 里声明，这两条只为旧库补列，
		// 重复执行由 ApplyMigrations 的 duplicate column 容错吞掉。
		`ALTER TABLE error_event ADD COLUMN first_request_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE error_event ADD COLUMN first_upstream_request_id TEXT NOT NULL DEFAULT ''`,

		// 旧 public 档合并键带 'public|' 前缀，新规则不带。剥前缀让存量未处理的公共
		// 故障事件无缝续接新日志，而不是变成永不更新的僵尸行再新建一条重复事件。
		//
		// 只改未处理行：已处置事件不再接收日志，剥了前缀反而会与同故障复发时新建的
		// 事件撞成同一个 merge_key，排查时看着像归集重复。它们的旧键留作历史原样。
		// 新事件的 merge_kind 恒为空串，故该条件只会命中存量行，可重复执行。
		`UPDATE error_event SET merge_key = SUBSTR(merge_key, 8)
		  WHERE status='unhandled' AND merge_kind='public' AND merge_key LIKE 'public|%'`,

		// 合并规则变更（取消 user 档、合并键统一为 station|channel|model|status）后，
		// 存量 user 档未处理事件的合并键已不可能再被命中，留在列表里只会成为永不
		// 更新的僵尸行，故一次性关闭。命中 0 行即视为已迁移过，可重复执行。
		`UPDATE error_event SET status='ignored',
		        resolution='合并规则变更：取消用户侧档，合并键统一为 站点|渠道|模型|状态码，本事件由系统自动关闭',
		        handled_by='system'
		  WHERE status='unhandled' AND merge_kind='user'`,

		// alert_state：事件告警收敛状态。首报后静默，除非命中「再次告警」阈值（见 errmon_config）；
		// 事件处置/改回未处理时删记录即重置。
		`CREATE TABLE IF NOT EXISTS alert_state (
			event_id   INTEGER NOT NULL PRIMARY KEY,
			first_at   INTEGER NOT NULL,
			last_at    INTEGER NOT NULL,
			sent_count INTEGER NOT NULL DEFAULT 0,
			acked      INTEGER NOT NULL DEFAULT 0
		)`,
		// last_log_id：上次推送时该事件已归入的最大 error_log.id，作为「新报错」的计数起点。
		// 用日志 id 而非时间：上游落库有延迟，按推送时刻切会把推送后才入库的旧日志漏算或重算。
		`ALTER TABLE alert_state ADD COLUMN last_log_id INTEGER NOT NULL DEFAULT 0`,
		// 存量收敛记录补水位为当前最大日志 id，否则上线首轮会把历史日志全当成新报错触发再次告警。
		// 新记录写入时水位必然 >0（事件至少有一条日志），故该条件只命中存量行，可重复执行。
		`UPDATE alert_state SET last_log_id = COALESCE(
			(SELECT MAX(id) FROM error_log WHERE error_log.event_id = alert_state.event_id), 0)
		  WHERE last_log_id = 0`,

		// errmon_config：全局单行配置（id=1）。两列均为 0 表示关闭再次告警，
		// 即保持「每个事件只告警一次」的原行为。
		`CREATE TABLE IF NOT EXISTS errmon_config (
			id                 INTEGER PRIMARY KEY,
			realert_window_min INTEGER NOT NULL DEFAULT 0,  -- 再次告警统计窗口（分钟）
			realert_min_logs   INTEGER NOT NULL DEFAULT 0,  -- 窗口内新增报错达到此数即再次告警
			updated_at         INTEGER NOT NULL DEFAULT 0,
			updated_by         TEXT    NOT NULL DEFAULT ''
		)`,
	}
}
