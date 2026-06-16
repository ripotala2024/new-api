// Package dashboard 渠道健康总览：周期聚合主站渠道状态(channels_list_all)与时间窗错误数
// (report.error_count_by_channel)为健康快照，落本地库供趋势展示。只读聚合，不处置渠道。
package dashboard

// NS 是 dashboard 的本地 SQLite 命名空间（data/dashboard.db）。
const NS = "dashboard"

// Migrations 返回健康快照表 DDL（幂等）。
func Migrations() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS health_snapshot (
			id                INTEGER PRIMARY KEY AUTOINCREMENT,
			ts                INTEGER NOT NULL,           -- 快照时间(秒级 unix)
			total             INTEGER NOT NULL,           -- 渠道总数
			enabled           INTEGER NOT NULL,           -- status=1
			manually_disabled INTEGER NOT NULL,           -- status=2
			auto_disabled     INTEGER NOT NULL,           -- status=3
			window_sec        INTEGER NOT NULL,           -- 错误统计时间窗(秒)
			total_errors      INTEGER NOT NULL,           -- 窗口内错误日志总数
			detail_json       TEXT    NOT NULL DEFAULT '' -- 渠道级错误明细(Top-N)序列化
		)`,
		`CREATE INDEX IF NOT EXISTS idx_health_snapshot_ts ON health_snapshot(ts)`,
	}
}
