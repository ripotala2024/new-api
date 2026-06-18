package model

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm/clause"
)

// sqlTemplateSeedItems 首发预置 SQL 模板。
func sqlTemplateSeedItems() []SqlTemplate {
	return []SqlTemplate{
		// ========== Query：报表（5 条）==========
		{
			Name: "report.consume_by_user_top_n",
			DbOp: "query",
			SqlText: "SELECT user_id, username, SUM(quota) AS total_quota, COUNT(*) AS request_count " +
				"FROM logs WHERE type = 2 AND created_at >= @cutoff_ms GROUP BY user_id, username " +
				"ORDER BY total_quota DESC LIMIT @n",
			ParamsSchema: `[
				{"name":"cutoff_ms","type":"int64","required":true},
				{"name":"n","type":"int","required":false,"default":20,"min":1,"max":1000}
			]`,
			Description: "最近的消费 Top N 用户（cutoff_ms 由调用方传毫秒时间戳，便于跨库统一）",
			MinRole:     10,
			Enabled:     true,
			MaxRows:     1000,
			TimeoutMs:   5000,
		},
		{
			Name: "report.consume_by_dept_daily",
			DbOp: "query",
			SqlText: "SELECT t.dept_id, l.created_at / 86400000 AS day_ms_bucket, " +
				"SUM(l.quota) AS total_quota, COUNT(*) AS request_count " +
				"FROM logs l JOIN tokens t ON t.id = l.token_id " +
				"WHERE l.type = 2 AND l.created_at >= @cutoff_ms " +
				"GROUP BY t.dept_id, day_ms_bucket ORDER BY day_ms_bucket DESC, total_quota DESC",
			ParamsSchema: `[{"name":"cutoff_ms","type":"int64","required":true}]`,
			Description:  "按部门 + 天聚合（day_ms_bucket = epoch_ms / 86400000）",
			MinRole:      10,
			Enabled:      true,
			MaxRows:      5000,
			TimeoutMs:    5000,
		},
		{
			Name: "report.consume_by_model_daily",
			DbOp: "query",
			SqlText: "SELECT model_name, created_at / 86400000 AS day_ms_bucket, " +
				"SUM(quota) AS total_quota, COUNT(*) AS request_count " +
				"FROM logs WHERE type = 2 AND created_at >= @cutoff_ms " +
				"AND (@model_filter = '' OR model_name LIKE @model_filter) " +
				"GROUP BY model_name, day_ms_bucket ORDER BY day_ms_bucket DESC, total_quota DESC",
			ParamsSchema: `[
				{"name":"cutoff_ms","type":"int64","required":true},
				{"name":"model_filter","type":"string","required":false,"default":"","max_length":128}
			]`,
			Description: "按模型 + 天聚合，model_filter 留空 = 全部",
			MinRole:     10,
			Enabled:     true,
			MaxRows:     5000,
			TimeoutMs:   5000,
		},
		{
			Name: "report.token_usage_distribution",
			DbOp: "query",
			SqlText: "SELECT id AS dept_id, name AS dept_name, total_quota, used_quota " +
				"FROM token_depts ORDER BY used_quota DESC LIMIT @n",
			ParamsSchema: `[{"name":"n","type":"int","required":false,"default":50,"min":1,"max":500}]`,
			Description:  "部门 token 使用率分布（used/total）",
			MinRole:      10,
			Enabled:      true,
			MaxRows:      500,
			TimeoutMs:    3000,
		},
		{
			Name: "report.error_logs_recent",
			DbOp: "query",
			SqlText: "SELECT id, created_at, user_id, username, channel_id, channel_name, model_name, content, other " +
				"FROM logs WHERE type = 5 AND created_at >= @cutoff_sec " +
				"AND (@channel_id = 0 OR channel_id = @channel_id) " +
				"ORDER BY created_at DESC LIMIT @n",
			ParamsSchema: `[
				{"name":"cutoff_sec","type":"int64","required":true},
				{"name":"channel_id","type":"int","required":false,"default":0},
				{"name":"n","type":"int","required":false,"default":100,"min":1,"max":1000}
			]`,
			Description: "最近错误日志（type=5），channel_id=0 不过滤；cutoff_sec 为秒级 unix",
			MinRole:     10,
			Enabled:     true,
			MaxRows:     1000,
			TimeoutMs:   3000,
		},

		// ========== Query：P3 analytics 预聚合 ==========
		{
			Name: "analytics.logs_daily_agg",
			DbOp: "query",
			SqlText: "SELECT channel_id, channel_name, user_id, username, token_id, token_name, model_name, " +
				"SUM(CASE WHEN type = 2 THEN quota ELSE 0 END) AS quota, " +
				"SUM(CASE WHEN type = 2 THEN 1 ELSE 0 END) AS consume_count, " +
				"SUM(CASE WHEN type = 5 THEN 1 ELSE 0 END) AS error_count, " +
				"SUM(CASE WHEN type = 2 THEN prompt_tokens ELSE 0 END) AS prompt_tokens, " +
				"SUM(CASE WHEN type = 2 THEN completion_tokens ELSE 0 END) AS completion_tokens " +
				"FROM logs WHERE created_at >= @from_sec AND created_at < @to_sec " +
				"AND type IN (2, 5) " +
				"GROUP BY channel_id, channel_name, user_id, username, token_id, token_name, model_name",
			ParamsSchema: `[
				{"name":"from_sec","type":"int64","required":true},
				{"name":"to_sec","type":"int64","required":true}
			]`,
			Description: "按天增量拉 logs 全维度组合聚合（type 2消费/5错误），from/to 为秒级 unix 左闭右开",
			MinRole:     10,
			Enabled:     true,
			MaxRows:     100000,
			TimeoutMs:   30000,
		},
		{
			Name: "analytics.cache_logs_daily",
			DbOp: "query",
			SqlText: "SELECT channel_id, channel_name, user_id, username, token_id, token_name, model_name, other " +
				"FROM logs WHERE type = 2 AND created_at >= @from_sec AND created_at < @to_sec",
			ParamsSchema: `[
				{"name":"from_sec","type":"int64","required":true},
				{"name":"to_sec","type":"int64","required":true}
			]`,
			Description: "按天拉 type=2 日志明细含 other（缓存 token 字段），ops-site agg_job Go 侧解析累加",
			MinRole:     10,
			Enabled:     true,
			MaxRows:     200000,
			TimeoutMs:   30000,
		},

		// ========== Exec：维护（2 条）==========
		{
			Name:         "maintenance.purge_old_logs",
			DbOp:         "exec",
			SqlText:      "DELETE FROM logs WHERE created_at < @cutoff_ms",
			ParamsSchema: `[{"name":"cutoff_ms","type":"int64","required":true}]`,
			Description:  "删除 cutoff_ms 之前的 logs（cutoff_ms 是毫秒）",
			MinRole:      100,
			Enabled:      true,
			TimeoutMs:    30000,
		},
		{
			Name:         "maintenance.purge_old_quota_data",
			DbOp:         "exec",
			SqlText:      "DELETE FROM quota_data WHERE created_at < @cutoff",
			ParamsSchema: `[{"name":"cutoff","type":"int","required":true}]`,
			Description:  "删除 quota_data（created_at 是秒级 unix）",
			MinRole:      100,
			Enabled:      true,
			TimeoutMs:    30000,
		},

		// ========== Query：ops-site 内部用（C12 follow-up）==========
		{
			Name: "channels_list_all",
			DbOp: "query",
			SqlText: "SELECT id, name, type, status, base_url, models " +
				"FROM channels ORDER BY id LIMIT @limit",
			ParamsSchema: `[{"name":"limit","type":"int","required":false,"default":1000,"min":1,"max":2000}]`,
			Description:  "ops-site 列出全部渠道（含禁用），用于 /channel 页",
			MinRole:      10,
			Enabled:      true,
			MaxRows:      2000,
			TimeoutMs:    5000,
		},
		{
			Name: "channels_list_enabled",
			DbOp: "query",
			SqlText: "SELECT id, name, type, status, base_url, models " +
				"FROM channels WHERE status = @status ORDER BY id LIMIT @limit",
			ParamsSchema: `[
				{"name":"status","type":"int","required":false,"default":1},
				{"name":"limit","type":"int","required":false,"default":1000,"min":1,"max":2000}
			]`,
			Description: "ops-site 列出指定 status 渠道（默认 enabled），channelcache 使用",
			MinRole:     10,
			Enabled:     true,
			MaxRows:     2000,
			TimeoutMs:   5000,
		},
		{
			Name: "report.error_count_by_channel",
			DbOp: "query",
			SqlText: "SELECT channel_id, COUNT(*) AS error_count " +
				"FROM logs WHERE type = 5 AND created_at >= @from_sec " +
				"GROUP BY channel_id ORDER BY error_count DESC LIMIT @limit",
			ParamsSchema: `[{"name":"from_sec","type":"int64","required":true,"min":0},{"name":"limit","type":"int","required":false,"default":1000,"min":1,"max":2000}]`,
			Description:  "ops-site 渠道页：按渠道统计指定时间窗(秒级 from_sec)内错误日志数",
			MinRole:      10,
			Enabled:      true,
			MaxRows:      2000,
			TimeoutMs:    5000,
		},

		// ========== Query：ops-site dashboard v2 多维分析（秒级时间窗）==========
		{
			Name: "dashboard.kpi_summary",
			DbOp: "query",
			SqlText: "SELECT SUM(CASE WHEN type = 2 THEN 1 ELSE 0 END) AS calls, " +
				"SUM(CASE WHEN type = 2 THEN quota ELSE 0 END) AS quota, " +
				"SUM(CASE WHEN type = 2 THEN prompt_tokens ELSE 0 END) AS prompt_tokens, " +
				"SUM(CASE WHEN type = 2 THEN completion_tokens ELSE 0 END) AS completion_tokens, " +
				"SUM(CASE WHEN type = 5 THEN 1 ELSE 0 END) AS errors " +
				"FROM logs WHERE created_at >= @from_sec AND created_at < @to_sec AND type IN (2, 5) " +
				"AND (@user_id = 0 OR user_id = @user_id)",
			ParamsSchema: `[
				{"name":"from_sec","type":"int64","required":true,"min":0},
				{"name":"to_sec","type":"int64","required":true,"min":0},
				{"name":"user_id","type":"int64","required":false,"default":0}
			]`,
			Description: "dashboard v2 概览 KPI：窗口内调用数/消耗/tokens/错误数（可选 user_id 过滤，0=全部）",
			MinRole:     10,
			Enabled:     true,
			MaxRows:     10,
			TimeoutMs:   8000,
		},
		{
			Name: "dashboard.rank_by_channel",
			DbOp: "query",
			SqlText: "SELECT channel_id AS dim_id, '' AS dim_name, " +
				"SUM(CASE WHEN type = 2 THEN 1 ELSE 0 END) AS calls, " +
				"SUM(CASE WHEN type = 2 THEN quota ELSE 0 END) AS quota, " +
				"SUM(CASE WHEN type = 2 THEN prompt_tokens + completion_tokens ELSE 0 END) AS tokens, " +
				"SUM(CASE WHEN type = 5 THEN 1 ELSE 0 END) AS errors " +
				"FROM logs WHERE created_at >= @from_sec AND created_at < @to_sec AND type IN (2, 5) " +
				"AND (@user_id = 0 OR user_id = @user_id) " +
				"GROUP BY channel_id ORDER BY calls DESC LIMIT @n",
			ParamsSchema: `[
				{"name":"from_sec","type":"int64","required":true,"min":0},
				{"name":"to_sec","type":"int64","required":true,"min":0},
				{"name":"user_id","type":"int64","required":false,"default":0},
				{"name":"n","type":"int","required":false,"default":50,"min":1,"max":100}
			]`,
			Description: "dashboard v2 渠道维度排行（四指标全列，dim_name 由调用方补名）",
			MinRole:     10,
			Enabled:     true,
			MaxRows:     100,
			TimeoutMs:   8000,
		},
		{
			Name: "dashboard.rank_by_user",
			DbOp: "query",
			SqlText: "SELECT user_id AS dim_id, username AS dim_name, " +
				"SUM(CASE WHEN type = 2 THEN 1 ELSE 0 END) AS calls, " +
				"SUM(CASE WHEN type = 2 THEN quota ELSE 0 END) AS quota, " +
				"SUM(CASE WHEN type = 2 THEN prompt_tokens + completion_tokens ELSE 0 END) AS tokens, " +
				"SUM(CASE WHEN type = 5 THEN 1 ELSE 0 END) AS errors " +
				"FROM logs WHERE created_at >= @from_sec AND created_at < @to_sec AND type IN (2, 5) " +
				"AND (@user_id = 0 OR user_id = @user_id) " +
				"GROUP BY user_id, username ORDER BY calls DESC LIMIT @n",
			ParamsSchema: `[
				{"name":"from_sec","type":"int64","required":true,"min":0},
				{"name":"to_sec","type":"int64","required":true,"min":0},
				{"name":"user_id","type":"int64","required":false,"default":0},
				{"name":"n","type":"int","required":false,"default":50,"min":1,"max":100}
			]`,
			Description: "dashboard v2 用户维度排行（四指标全列）",
			MinRole:     10,
			Enabled:     true,
			MaxRows:     100,
			TimeoutMs:   8000,
		},
		{
			Name: "dashboard.rank_by_token",
			DbOp: "query",
			SqlText: "SELECT token_id AS dim_id, token_name AS dim_name, " +
				"SUM(CASE WHEN type = 2 THEN 1 ELSE 0 END) AS calls, " +
				"SUM(CASE WHEN type = 2 THEN quota ELSE 0 END) AS quota, " +
				"SUM(CASE WHEN type = 2 THEN prompt_tokens + completion_tokens ELSE 0 END) AS tokens, " +
				"SUM(CASE WHEN type = 5 THEN 1 ELSE 0 END) AS errors " +
				"FROM logs WHERE created_at >= @from_sec AND created_at < @to_sec AND type IN (2, 5) " +
				"AND (@user_id = 0 OR user_id = @user_id) " +
				"GROUP BY token_id, token_name ORDER BY calls DESC LIMIT @n",
			ParamsSchema: `[
				{"name":"from_sec","type":"int64","required":true,"min":0},
				{"name":"to_sec","type":"int64","required":true,"min":0},
				{"name":"user_id","type":"int64","required":false,"default":0},
				{"name":"n","type":"int","required":false,"default":50,"min":1,"max":100}
			]`,
			Description: "dashboard v2 令牌维度排行（四指标全列）",
			MinRole:     10,
			Enabled:     true,
			MaxRows:     100,
			TimeoutMs:   8000,
		},
		{
			Name: "dashboard.rank_by_model",
			DbOp: "query",
			SqlText: "SELECT model_name AS dim_id, model_name AS dim_name, " +
				"SUM(CASE WHEN type = 2 THEN 1 ELSE 0 END) AS calls, " +
				"SUM(CASE WHEN type = 2 THEN quota ELSE 0 END) AS quota, " +
				"SUM(CASE WHEN type = 2 THEN prompt_tokens + completion_tokens ELSE 0 END) AS tokens, " +
				"SUM(CASE WHEN type = 5 THEN 1 ELSE 0 END) AS errors " +
				"FROM logs WHERE created_at >= @from_sec AND created_at < @to_sec AND type IN (2, 5) " +
				"AND (@user_id = 0 OR user_id = @user_id) " +
				"GROUP BY model_name ORDER BY calls DESC LIMIT @n",
			ParamsSchema: `[
				{"name":"from_sec","type":"int64","required":true,"min":0},
				{"name":"to_sec","type":"int64","required":true,"min":0},
				{"name":"user_id","type":"int64","required":false,"default":0},
				{"name":"n","type":"int","required":false,"default":50,"min":1,"max":100}
			]`,
			Description: "dashboard v2 模型维度排行（四指标全列）",
			MinRole:     10,
			Enabled:     true,
			MaxRows:     100,
			TimeoutMs:   8000,
		},
		{
			Name: "dashboard.trend_daily",
			DbOp: "query",
			SqlText: "SELECT (created_at / 86400) AS day_bucket, " +
				"SUM(CASE WHEN type = 2 THEN 1 ELSE 0 END) AS calls, " +
				"SUM(CASE WHEN type = 2 THEN quota ELSE 0 END) AS quota, " +
				"SUM(CASE WHEN type = 5 THEN 1 ELSE 0 END) AS errors " +
				"FROM logs WHERE created_at >= @from_sec AND created_at < @to_sec AND type IN (2, 5) " +
				"AND (@user_id = 0 OR user_id = @user_id) " +
				"GROUP BY day_bucket ORDER BY day_bucket ASC",
			ParamsSchema: `[
				{"name":"from_sec","type":"int64","required":true,"min":0},
				{"name":"to_sec","type":"int64","required":true,"min":0},
				{"name":"user_id","type":"int64","required":false,"default":0}
			]`,
			Description: "dashboard v2 时间趋势：按天(秒级 created_at/86400)聚合调用数/消耗/错误数",
			MinRole:     10,
			Enabled:     true,
			MaxRows:     100,
			TimeoutMs:   8000,
		},
		{
			Name: "dashboard.user_list",
			DbOp: "query",
			SqlText: "SELECT user_id, username, SUM(CASE WHEN type = 2 THEN quota ELSE 0 END) AS quota " +
				"FROM logs WHERE created_at >= @from_sec AND created_at < @to_sec AND type = 2 " +
				"GROUP BY user_id, username ORDER BY quota DESC LIMIT @n",
			ParamsSchema: `[
				{"name":"from_sec","type":"int64","required":true,"min":0},
				{"name":"to_sec","type":"int64","required":true,"min":0},
				{"name":"n","type":"int","required":false,"default":200,"min":1,"max":1000}
			]`,
			Description: "dashboard v2 过滤栏用户下拉：窗口内有消费的用户（按消耗降序）",
			MinRole:     10,
			Enabled:     true,
			MaxRows:     1000,
			TimeoutMs:   8000,
		},
	}
}

// SeedSqlTemplates 首发预置模板。仅当 name 不存在时创建（不覆盖手改）。
func SeedSqlTemplates() error {
	seeds := sqlTemplateSeedItems()
	for i := range seeds {
		s := seeds[i]
		if err := DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&s).Error; err != nil {
			common.SysLog("sql_template seed: " + s.Name + ": " + err.Error())
		}
	}
	reconcileErrorLogsTemplate()
	return nil
}

// reconcileErrorLogsTemplate 幂等校准 report.error_logs_recent 模板：
// 该模板原出参缺 other 列（status_code 藏于 other JSON），ops-site 渠道质量中心需要它。
// 因 SeedSqlTemplates 用 OnConflict DoNothing 不更新已存在记录，故对这一模板做定向 upsert：
// 仅当现有 SqlText 不含 "other" 时才更新，避免覆盖管理员手改、且重复执行安全。
func reconcileErrorLogsTemplate() {
	const name = "report.error_logs_recent"
	existing, err := GetSqlTemplateByName(name)
	if err != nil {
		return // 不存在则上面的 seed 已按新定义创建，无需校准
	}
	if strings.Contains(existing.SqlText, " other ") || strings.Contains(existing.SqlText, ", other") {
		return // 已含 other 列，幂等返回
	}
	for _, s := range sqlTemplateSeedItems() {
		if s.Name != name {
			continue
		}
		existing.SqlText = s.SqlText
		existing.ParamsSchema = s.ParamsSchema
		if err := DB.Save(existing).Error; err != nil {
			common.SysLog("sql_template reconcile " + name + ": " + err.Error())
		}
		return
	}
}
