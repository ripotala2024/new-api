package store

// Migrations 返回幂等 DDL。本服务私有 SQLite，不受主站三库兼容约束，
// 可以放心用 SQLite 特性。
func Migrations() []string {
	return []string{
		// probe_runs：一次检测任务一行，从发起到终态的全生命周期。
		//
		// 为什么 verdict_key 不加 CHECK 约束：这一列有两套取值域共存——
		// 深测返回 official/official_flawed/unofficial/reversed/not_claude，
		// 浅测返回 attr_match/attr_uncertain。而且 cctest 可能新增判定
		// （spec §12 记录了浅测疑似存在未观测到的第三种取值）。加约束会让
		// 未知判定写入失败，等于丢掉一次已付费的检测结果——这正是最该留痕的
		// 那一类结果。
		//
		// 为什么 scores / token_audit / attribution / raw 用 TEXT 存 JSON 而
		// 不拆列：维度与字段由 cctest 决定，他们加一维不该要我们改 schema。
		// 查询时在 Go 侧解析。
		//
		// 为什么 swap_suspected 从 attribution 里提取成独立列：它是"模型是否
		// 被换"的直接结论，告警与筛选都要按它过滤，留在 JSON 里就无法走索引。
		`CREATE TABLE IF NOT EXISTS probe_runs (
			id                INTEGER PRIMARY KEY AUTOINCREMENT,
			tier_id           TEXT    NOT NULL,
			model             TEXT    NOT NULL,
			-- depth 是我们发起时的意图（shallow/deep），
			-- mode 是 cctest 回报的实际模式。两者冗余但都存：
			-- 不一致说明请求参数没按预期生效，是个该被看见的信号。
			depth             TEXT    NOT NULL,
			mode              TEXT    NOT NULL DEFAULT '',
			provider          TEXT    NOT NULL DEFAULT '',
			cctest_task_id    TEXT    NOT NULL DEFAULT '',
			status            TEXT    NOT NULL,
			failure_kind      TEXT    NOT NULL DEFAULT '',
			error_message     TEXT    NOT NULL DEFAULT '',
			verdict_key       TEXT    NOT NULL DEFAULT '',
			total_score       INTEGER,
			response_model    TEXT    NOT NULL DEFAULT '',
			stream_channel    TEXT    NOT NULL DEFAULT '',
			non_stream_channel TEXT   NOT NULL DEFAULT '',
			latency_ms        INTEGER,
			swap_suspected    INTEGER,
			scores_json       TEXT    NOT NULL DEFAULT '',
			token_audit_json  TEXT    NOT NULL DEFAULT '',
			attribution_json  TEXT    NOT NULL DEFAULT '',
			raw_json          TEXT    NOT NULL DEFAULT '',
			started_at        INTEGER NOT NULL,
			finished_at       INTEGER NOT NULL DEFAULT 0
		)`,

		// 主看板要"每个 tier×model 的最新一条"，详情页要按组合取趋势：
		// 两者都走这个复合索引。
		`CREATE INDEX IF NOT EXISTS idx_runs_combo ON probe_runs(tier_id, model, started_at DESC)`,
		// 重启恢复要扫 pending/running。
		`CREATE INDEX IF NOT EXISTS idx_runs_status ON probe_runs(status)`,
		// 历史页与保留窗口过滤按时间。
		`CREATE INDEX IF NOT EXISTS idx_runs_started ON probe_runs(started_at)`,

		// settings_revisions：管理员在页面上改过的配置覆盖项，一次保存一行。
		//
		// 为什么只追加不更新：分数断层的常见成因是"改了档位/换了节奏/换了 key"
		// 而非质量真的变差。只存当前值的话，看板上一条分数台阶就无从解释；
		// 有了版本流，把变更时刻与分数曲线对齐即可判断。
		// 代价是表会一直长——但一行是几百字节且只在人工保存时产生，
		// 比"改配置的历史查不到"便宜得多。
		//
		// 为什么当前配置就是 MAX(id) 那一行而不另立"当前"标记：
		// 两处状态就有不一致的可能，而"最新一行即生效"无法不一致。
		//
		// 为什么整份覆盖存成 JSON 而非 diff：回放 diff 链才能得到当前值，
		// 一旦中间某行损坏后面全废；整份快照任取一行都能独立解读。
		`CREATE TABLE IF NOT EXISTS settings_revisions (
			id           INTEGER PRIMARY KEY AUTOINCREMENT,
			payload_json TEXT    NOT NULL,
			note         TEXT    NOT NULL DEFAULT '',
			created_at   INTEGER NOT NULL
		)`,
	}
}
