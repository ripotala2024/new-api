package archive

type archivableTable struct {
	name  string
	tsCol string // 用于 WHERE <tsCol> < cutoff
}

// archivableTables 5 张历史表白名单（硬编码）。
// audit_log / secret_store 永不出现于此（C5 强约束）。
var archivableTables = []archivableTable{
	{name: "probe_history", tsCol: "ts"},
	{name: "error_aggregation", tsCol: "window_end"},
	{name: "balance_history", tsCol: "ts"},
	{name: "alert_history", tsCol: "ts"},
	{name: "cron_run_history", tsCol: "started_at"},
}
