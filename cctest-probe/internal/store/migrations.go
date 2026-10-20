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

		// availability_probes：一次可用性探针一行。
		//
		// 与 probe_runs 分表而非共用：两者的字段几乎不重叠（这边没有分数、
		// 没有 cctest 任务 id、没有判定键），而共表会让 probe_runs 的每一行
		// 多出一半恒为空的列。更要紧的是保留策略不同——探针按天删，
		// 质量检测历史是付费产生的，一行都不删。
		//
		// 为什么 outcome 不加 CHECK 约束：同 verdict_key。将来加一种判定时
		// 约束会让写入失败，等于丢掉一次已发生的探测。
		//
		// 为什么 http_status 允许 0：传输层失败没有状态码。用 0 而非 NULL
		// 是因为查询里要按它分组，NULL 在 SQL 里的传染性比一个哨兵值麻烦。
		`CREATE TABLE IF NOT EXISTS availability_probes (
			id            INTEGER PRIMARY KEY AUTOINCREMENT,
			tier_id       TEXT    NOT NULL,
			model         TEXT    NOT NULL,
			provider      TEXT    NOT NULL DEFAULT '',
			outcome       TEXT    NOT NULL,
			http_status   INTEGER NOT NULL DEFAULT 0,
			latency_ms    INTEGER NOT NULL DEFAULT 0,
			error_message TEXT    NOT NULL DEFAULT '',
			-- scheduled / manual。都计入状态机，但排障时要能区分
			-- 某条记录是人点出来的还是自己跑的。
			source        TEXT    NOT NULL DEFAULT 'scheduled',
			-- 该轮的整体判定。空串 = 正常轮；'probe_side' = 同轮 >= 2 个组合
			-- 全部 transport_error，判为探针侧异常。
			--
			-- 必须标在行上而非只算在内存里：它是"这次失败是我们的还是他们的"
			-- 的唯一依据。不落库的话历史数据永久失去这个区分，而公开面的
			-- outcome 归并（failed vs no_data）也就没了依据。
			round_verdict TEXT    NOT NULL DEFAULT '',
			probed_at     INTEGER NOT NULL
		)`,

		// 旧库补列：CREATE TABLE IF NOT EXISTS 对已存在的表不生效，
		// 故 round_verdict 要单独 ADD COLUMN。重复执行会报 duplicate column，
		// applyMigrations 已按幂等忽略。
		`ALTER TABLE availability_probes ADD COLUMN round_verdict TEXT NOT NULL DEFAULT ''`,

		// 看板取"每组合最新一条"、详情页取趋势、可用率统计按组合+时间窗，
		// 三者都走这个复合索引。
		`CREATE INDEX IF NOT EXISTS idx_probes_combo ON availability_probes(tier_id, model, probed_at DESC)`,
		// 到期清理按时间全表扫，没索引会随表增长越来越慢。
		`CREATE INDEX IF NOT EXISTS idx_probes_probed ON availability_probes(probed_at)`,

		// availability_state：每个 tier×model 的当前状态，一组合一行。
		//
		// 为什么单独存而不是每次从 availability_probes 现算：连败/连胜计数
		// 是状态机的内部状态，现算要回溯到上一次状态翻转，而那个边界本身
		// 就要靠计数确定——会绕回来。存一行当前状态，每次探针后增量更新。
		//
		// 为什么 changed_at 与 updated_at 都存：前者是状态翻转的时刻
		// （"已故障 2 小时"要用它算），后者是最后一次探针的时刻
		// （"5 分钟没更新"说明调度器停了）。合成一个就丢掉一个信号。
		`CREATE TABLE IF NOT EXISTS availability_state (
			tier_id           TEXT    NOT NULL,
			model             TEXT    NOT NULL,
			status            TEXT    NOT NULL,
			consecutive_fails INTEGER NOT NULL DEFAULT 0,
			consecutive_oks   INTEGER NOT NULL DEFAULT 0,
			-- 状态翻转时刻。用于"已故障多久"。
			changed_at        INTEGER NOT NULL,
			-- 最后一次探针时刻。用于判断调度器是否还在跑。
			updated_at        INTEGER NOT NULL,
			PRIMARY KEY (tier_id, model)
		)`,
	}
}
