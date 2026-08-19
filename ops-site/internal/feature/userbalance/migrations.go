// Package userbalance 用户余额监控：跨全部运营站点采集「用户额度」与「令牌额度/过期时间」，
// 名单内对象余额跌破阈值或令牌临近过期时推钉钉。
//
// 与既有 datasource「余额监控」的区别：后者监控 ops 自己在**上游供应商**的账户余额，
// 本功能监控**主站自身**的用户与令牌额度，两者数据源、告警对象、配置都不相交。
//
// 数据来源全部走官方 REST（GET /api/user/、GET /api/user/search、GET /api/token/all、
// GET /api/token/all/search、GET /api/status），不碰主站库，不用 SQLExec。
package userbalance

// NS 是本功能在 localstore 中的命名空间（data/userbalance.db）。
const NS = "userbalance"

// Migrations 返回建表 DDL（幂等）。三张表：
//   - ub_station_config：站点级默认阈值（用户档/令牌档/临期天数）
//   - ub_watch：监控名单（可按对象覆盖阈值与临期天数）
//   - ub_alert_state：(对象, 告警类型) 维度的告警收敛状态
//   - ub_check：最近一次采集结果
//
// 额度类列一律 INTEGER（主站 quota 原始单位，不做货币换算）。早期版本这些列是 REAL，
// 而 SQLite 不支持 ALTER COLUMN 改类型；查询侧统一 CAST(... AS INTEGER) 兼容旧库，
// 否则 REAL 亲和存的 5000000.0 会被 database/sql 格式化成 "5e+06" 而 ParseInt 失败。
func Migrations() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS ub_station_config (
			station_id      TEXT    PRIMARY KEY,
			user_threshold  INTEGER NOT NULL DEFAULT 0,
			token_threshold INTEGER NOT NULL DEFAULT 0,
			expiry_days     INTEGER NOT NULL DEFAULT 0,
			updated_at      INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS ub_watch (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			station_id  TEXT    NOT NULL,
			kind        TEXT    NOT NULL,             -- user | token
			object_id   INTEGER NOT NULL,             -- 主站用户 id 或令牌 id
			object_name TEXT    NOT NULL DEFAULT '',  -- 用户名 / 令牌名快照，供告警文案
			owner       TEXT    NOT NULL DEFAULT '',  -- 令牌所属用户名；kind=user 时空
			threshold   INTEGER NOT NULL DEFAULT 0,   -- >0 覆盖站点默认；0 用站点默认（quota 单位）
			expiry_days INTEGER NOT NULL DEFAULT 0,   -- >0 覆盖站点默认；0 用站点默认
			enabled     INTEGER NOT NULL DEFAULT 1,
			created_at  INTEGER NOT NULL,
			UNIQUE(station_id, kind, object_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ub_watch_station ON ub_watch(station_id, kind)`,
		// ub_alert_state 是 (对象, 告警类型) 维度的收敛状态，语义与 datasource.alert_state
		// 对齐（第 1 报立即、第 2 报 ≥5min、第 3 报 ≥30min、之后静默；条件消失删记录即重置）。
		// 键比 datasource 多两列：那边对象是单个 target_id，这里是 (station, kind, object_id)。
		`CREATE TABLE IF NOT EXISTS ub_alert_state (
			station_id  TEXT    NOT NULL,
			kind        TEXT    NOT NULL,
			object_id   INTEGER NOT NULL,
			alert_type  TEXT    NOT NULL,             -- balance | expiry
			first_at    INTEGER NOT NULL,             -- 本轮首报时刻（秒）
			last_at     INTEGER NOT NULL,             -- 最近一次实际发送时刻（秒）
			sent_count  INTEGER NOT NULL DEFAULT 0,   -- 已发送次数 1..3
			acked       INTEGER NOT NULL DEFAULT 0,   -- 人工确认静默
			detail      TEXT    NOT NULL DEFAULT '',  -- 触发时的判定态（below / soon / expired），供页面展示
			PRIMARY KEY (station_id, kind, object_id, alert_type)
		)`,
		// ub_check 记录每个对象最近一次采集结果，与告警收敛解耦：
		// 收敛状态在条件消失时会被删除，但页面仍需显示「最近检查时间/余额」。
		`CREATE TABLE IF NOT EXISTS ub_check (
			station_id TEXT    NOT NULL,
			kind       TEXT    NOT NULL,
			object_id  INTEGER NOT NULL,
			balance    INTEGER NOT NULL DEFAULT 0,
			state      TEXT    NOT NULL DEFAULT '',
			checked_at INTEGER NOT NULL,
			PRIMARY KEY (station_id, kind, object_id)
		)`,
	}
}
