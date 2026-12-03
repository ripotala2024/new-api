// Package latmon 延迟预警有状态功能：定时拉主站消费日志(type=2) → 按
// 「渠道 + 模型」在近 N 分钟窗口内统计延迟超标占比 → 占比越线则归集为延迟事件
// 并推钉钉，供人工处置。
//
// # 延迟口径
//
// 流式请求取 Other.frt（首字延迟，毫秒）；非流式请求无首字概念，取 use_time
// （总耗时，秒）换算成毫秒。两类样本进同一个阈值比较，故事件上分列统计流式/
// 非流式命中数——长文本非流式请求的总耗时天然偏高，混在一起看不出阈值该不该
// 按类型分设。
//
// # 与 errmon 的分工
//
// errmon 拉业务站 type=5 错误日志（客户侧报错），latmon 拉主站 type=2 消费日志
// （延迟观测）。站点范围恰好互补：errmon 用 BusinessStations，latmon 用 MainStations。
package latmon

// NS 是 latmon 的本地 SQLite 命名空间（data/latmon.db）。
const NS = "latmon"

// Migrations 返回配置表 + 样本表 + 事件表 + 告警状态表 DDL（幂等）。
func Migrations() []string {
	return []string{
		// lat_config：全局单行配置（id 恒为 1）。阈值/占比/周期/最小样本数都放这里，
		// 页面可改。不按站点或模型分档——分档会让「为什么这个组合没报」变成需要
		// 逐层查覆盖关系的问题，而首版没有证据表明需要这种精细度。
		//
		// 各列为 0 时表示「未配置」，读取侧回落到 model.go 的默认常量，
		// 避免空库或漏列导致阈值变成 0 而全量命中。
		`CREATE TABLE IF NOT EXISTS lat_config (
			id            INTEGER PRIMARY KEY,
			threshold_ms  INTEGER NOT NULL DEFAULT 0,  -- 延迟阈值（毫秒），达到即计入命中
			ratio_pct     INTEGER NOT NULL DEFAULT 0,  -- 命中占比门槛（0-100），严格大于才建事件
			window_sec    INTEGER NOT NULL DEFAULT 0,  -- 判定窗口（秒）
			poll_sec      INTEGER NOT NULL DEFAULT 0,  -- 轮询周期（秒）
			min_samples   INTEGER NOT NULL DEFAULT 0,  -- 窗口内最少调用数，不足不判定
			retention_days INTEGER NOT NULL DEFAULT 7,
			updated_at    INTEGER NOT NULL DEFAULT 0,
			updated_by    TEXT    NOT NULL DEFAULT ''
		)`,

		`ALTER TABLE lat_config ADD COLUMN retention_days INTEGER NOT NULL DEFAULT 7`,

		// lat_sample：命中样本（延迟 ≥ 阈值的那条调用）的本地副本。
		// 只存命中的，不存窗口内全量——全量是为了算占比，算完即弃，落库无意义且量大。
		// (station_id, src_log_id) 唯一保证重复拉取幂等（窗口重叠是常态）。
		`CREATE TABLE IF NOT EXISTS lat_sample (
			id           INTEGER PRIMARY KEY AUTOINCREMENT,
			station_id   TEXT    NOT NULL,
			src_log_id   INTEGER NOT NULL,
			created_at   INTEGER NOT NULL,
			ingested_at  INTEGER NOT NULL,
			username     TEXT    NOT NULL DEFAULT '',
			token_id     INTEGER NOT NULL DEFAULT 0,
			token_name   TEXT    NOT NULL DEFAULT '',
			model_name   TEXT    NOT NULL DEFAULT '',
			channel_id   INTEGER NOT NULL DEFAULT 0,
			channel_name TEXT    NOT NULL DEFAULT '',
			request_id   TEXT    NOT NULL DEFAULT '',
			-- latency_ms 是归一化后的延迟：流式为 frt，非流式为 use_time×1000。
			-- 归一化值落库而非存原始 frt/use_time 两列，是因为列表与聚合永远按
			-- 归一化值排序比较，存原值会让每次查询都要重做 CASE 判断。
			latency_ms   INTEGER NOT NULL DEFAULT 0,
			is_stream    INTEGER NOT NULL DEFAULT 0,
			user_group   TEXT    NOT NULL DEFAULT '',
			event_id     INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_lat_sample_src ON lat_sample(station_id, src_log_id)`,
		`CREATE INDEX IF NOT EXISTS idx_lat_sample_event ON lat_sample(event_id, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_lat_sample_ts ON lat_sample(created_at)`,

		// lat_event：合并后的延迟事件，列表一行即一条。
		// merge_key = station|channel_id|model，不含状态码分量（延迟没有错误特征可分）。
		//
		// hit_count / stream_hits / nonstream_hits 可直接累加故落列；
		// 去重类统计（影响用户/令牌数）查询时对 lat_sample 实时 COUNT(DISTINCT)，
		// 与 errmon 同一取舍：增量维护去重计数需要额外记「已见集合」，不值当。
		`CREATE TABLE IF NOT EXISTS lat_event (
			id             INTEGER PRIMARY KEY AUTOINCREMENT,
			merge_key      TEXT    NOT NULL,
			station_id     TEXT    NOT NULL,
			channel_id     INTEGER NOT NULL DEFAULT 0,
			channel_name   TEXT    NOT NULL DEFAULT '',
			model_name     TEXT    NOT NULL DEFAULT '',
			-- 触发时的判定快照：让人看到「当时窗口里 100 次调用有 62 次超标」，
			-- 而不是只看到一个占比数字却无从判断样本量够不够。
			threshold_ms   INTEGER NOT NULL DEFAULT 0,
			ratio_pct      INTEGER NOT NULL DEFAULT 0,  -- 触发时实际占比（整数百分比）
			sample_total   INTEGER NOT NULL DEFAULT 0,  -- 触发时窗口内总调用数
			sample_hit     INTEGER NOT NULL DEFAULT 0,  -- 触发时窗口内命中数
			max_latency_ms INTEGER NOT NULL DEFAULT 0,  -- 历史最大延迟
			hit_count      INTEGER NOT NULL DEFAULT 0,  -- 累计命中样本数
			stream_hits    INTEGER NOT NULL DEFAULT 0,
			nonstream_hits INTEGER NOT NULL DEFAULT 0,
			first_seen     INTEGER NOT NULL,
			last_seen      INTEGER NOT NULL,
			status         TEXT    NOT NULL DEFAULT 'unhandled',
			resolution     TEXT    NOT NULL DEFAULT '',
			handled_by     TEXT    NOT NULL DEFAULT '',
			handled_at     INTEGER NOT NULL DEFAULT 0,
			created_at     INTEGER NOT NULL
		)`,
		// 未处置事件按合并键唯一：同一渠道同一模型持续超标只累加到一条。
		// 处置后该行 status 变更，下次再超标需要能新建独立事件（不带入上次结论），
		// 故唯一索引带 status 分量而非只用 merge_key。
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_lat_event_open ON lat_event(merge_key, status)`,
		`CREATE INDEX IF NOT EXISTS idx_lat_event_status_seen ON lat_event(status, last_seen)`,
		`CREATE INDEX IF NOT EXISTS idx_lat_event_station ON lat_event(station_id, last_seen)`,
		`CREATE INDEX IF NOT EXISTS idx_lat_event_created ON lat_event(created_at)`,

		// lat_alert_state：事件维度告警收敛状态，语义与 errmon.alert_state 完全一致
		// （首报立即发出，此后静默；处置后删记录即重置）。
		// 两处推同一个钉钉群，节奏不统一会让接收方无法形成稳定预期。
		`CREATE TABLE IF NOT EXISTS lat_alert_state (
			event_id   INTEGER PRIMARY KEY,
			first_at   INTEGER NOT NULL,
			last_at    INTEGER NOT NULL,
			sent_count INTEGER NOT NULL DEFAULT 0,
			acked      INTEGER NOT NULL DEFAULT 0
		)`,

		// lat_cursor：按站点记录已拉取到的日志时间水位，避免每轮重扫整个窗口。
		// 与 errmon 同一取舍：不加 1 秒偏移，同秒重复由 uq_lat_sample_src 兜住，
		// 加偏移会漏掉同秒日志。
		`CREATE TABLE IF NOT EXISTS lat_cursor (
			station_id TEXT    PRIMARY KEY,
			last_sec   INTEGER NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL DEFAULT 0
		)`,
	}
}
