package archive

type archivableTable struct {
	name    string
	tsCol   string   // 用于 WHERE <tsCol> < cutoff
	columns []string // C12: 显式列名，避免 SELECT * schema 漂移
}

// archivableTables 5 张历史表白名单（硬编码）。
// audit_log / secret_store 永不出现于此（C5 强约束）。
//
// columns 必须与 migrations.ArchiveTablesSchemaSQL 中的列定义保持一致；
// 任一列变动 → 同时更新此处 + scripts/regen_archive_schema.sh 重生 schema。
var archivableTables = []archivableTable{
	{
		name:  "probe_history",
		tsCol: "ts",
		columns: []string{
			"id", "channel_id", "endpoint", "http_status", "err_msg",
			"error_category", "latency_ms", "metadata_json", "source",
			"ts", "created_at", "updated_at",
		},
	},
	{
		name:  "error_aggregation",
		tsCol: "window_end",
		columns: []string{
			"id", "channel_id", "error_code", "window_start", "window_end",
			"count", "sample", "created_at", "updated_at", "source",
		},
	},
	{
		name:  "balance_history",
		tsCol: "ts",
		columns: []string{
			"id", "station_id", "ts", "quota", "used_quota", "balance",
			"currency", "status", "source", "error_msg", "created_at",
		},
	},
	{
		name:  "alert_history",
		tsCol: "ts",
		columns: []string{
			"id", "rule_id", "ts", "channel", "payload", "ok", "err_msg",
			"dedup_key", "created_at", "updated_at",
		},
	},
	{
		name:  "cron_run_history",
		tsCol: "started_at",
		columns: []string{
			"id", "job_id", "started_at", "finished_at", "status", "err_msg",
			"created_at", "updated_at",
		},
	},
}
