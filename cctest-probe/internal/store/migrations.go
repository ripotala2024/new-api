package store

import (
	"database/sql"
	"errors"
	"fmt"
)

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

		// group_id 同理。可用性检测从「档位 → 模型」改为「档位 → 分组 → 模型」
		// 之后，同一个模型在不同分组里绑不同上游渠道，可用性彼此独立——
		// 不带分组的记录无法区分它们。
		`ALTER TABLE availability_probes ADD COLUMN group_id TEXT NOT NULL DEFAULT ''`,

		// 看板取"每组合最新一条"、详情页取趋势、可用率统计按组合+时间窗，
		// 三者都走这个复合索引。三元版本替代旧的二元索引。
		`CREATE INDEX IF NOT EXISTS idx_probes_combo3 ON availability_probes(tier_id, group_id, model, probed_at DESC)`,
		// 旧的二元索引要丢掉：所有读路径现在都带 group_id，它一条查询都
		// 用不上，但每次插入仍要维护。按 349 组合 × 96 轮/天约 33k 行/天算，
		// 留着它纯粹是写放大加磁盘占用。
		`DROP INDEX IF EXISTS idx_probes_combo`,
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
		// 主键是三元 (tier_id, group_id, model)：分组是渠道边界，同一个
		// 模型在不同分组里的状态必须各存一行。
		`CREATE TABLE IF NOT EXISTS availability_state (
			tier_id           TEXT    NOT NULL,
			group_id          TEXT    NOT NULL DEFAULT '',
			model             TEXT    NOT NULL,
			status            TEXT    NOT NULL,
			consecutive_fails INTEGER NOT NULL DEFAULT 0,
			consecutive_oks   INTEGER NOT NULL DEFAULT 0,
			-- 状态翻转时刻。用于"已故障多久"。
			changed_at        INTEGER NOT NULL,
			-- 最后一次探针时刻。用于判断调度器是否还在跑。
			updated_at        INTEGER NOT NULL,
			PRIMARY KEY (tier_id, group_id, model)
		)`,

		// manual_tests：人工智力测试截图，一个「档位×模型」一行。
		//
		// 为什么与 probe_runs 分表：两者的产生方式与生命周期都不同。
		// probe_runs 是付费机器检测的连续流，一行都不删；这张表是人主动放上去
		// 的一张名片，只保留最新一张，重传即替换。更要紧的是它不参与评分——
		// 共表会让「总分」这一列对人工记录恒为空，而那正是最容易被误读成
		// 「这个模型没测出分」的形状。
		//
		// 为什么主键是 (tier_id, model) 而不是自增 id：一个组合只能有一条，
		// 用复合主键让这个约束由数据库保证，而不是靠每个写入路径各自先查后写。
		// availability_state 用的是同一个模式。
		//
		// tier_id 的口径与 probe_runs 一致：分组模式下它是分组 id，
		// 否则是档位 id（见 store.Run.TierID 注释）。
		`CREATE TABLE IF NOT EXISTS manual_tests (
			tier_id       TEXT    NOT NULL,
			model         TEXT    NOT NULL,
			-- 相对 manual-tests/ 的文件名，不含目录。
			-- 存相对名而非绝对路径：挂卷在宿主与容器里的绝对路径不同，
			-- 存绝对路径会让一份库换个部署方式就全部指向不存在的位置。
			image_name    TEXT    NOT NULL,
			image_type    TEXT    NOT NULL,
			image_size    INTEGER NOT NULL,
			-- 人工给的一行结论。长度上限在应用层校验（按 rune 计，不是字节）。
			conclusion    TEXT    NOT NULL DEFAULT '',
			-- 人工测试发生的日期，存 YYYY-MM-DD 字符串。
			-- 为什么不存 unix 时间戳：它是人填的一个日历日期，没有时刻语义。
			-- 存时间戳就要选一个时区来解释它，而「2026-11-05」在哪个时区都该
			-- 显示成同一天。
			tested_on     TEXT    NOT NULL,
			-- 对外可见开关。关闭时访客侧完全看不到这条（含图片端点）。
			-- 默认 0：刚传一张草稿图直接上公开面是不可逆的（访客可能已经看到），
			-- 而多点一次开关是可逆的。
			public_visible INTEGER NOT NULL DEFAULT 0,
			-- 人工给的 0-100 分，选填。-1 表示没填。
			--
			-- 为什么用 -1 而不是 NULL 表达「没填」：这一列的读路径要在
			-- scanManualTest 里落进非指针的 int，NULL 得多一层 sql.NullInt64
			-- 转换，而每个写入点都要记得构造它。-1 落在合法区间 [0,100] 之外，
			-- 单个哨兵值就能表达，且 NOT NULL DEFAULT 让旧行自动有值。
			--
			-- 为什么与 probe_runs.total_score 分开存：那是 11 维机器评分
			-- （满分 110 折算），这是人看完回答后给的印象分。两者口径不同，
			-- 混进一列会让趋势图把人工分和机器分连成一条线。
			manual_score  INTEGER NOT NULL DEFAULT -1,
			created_at    INTEGER NOT NULL,
			updated_at    INTEGER NOT NULL,
			PRIMARY KEY (tier_id, model)
		)`,

		// 旧库补列。manual_tests 在上一个版本就已建表，CREATE TABLE
		// IF NOT EXISTS 不会给它加 manual_score——本地库里那条已配好的
		// 记录正是这种情况。applyMigrations 按幂等忽略 duplicate column。
		`ALTER TABLE manual_tests ADD COLUMN manual_score INTEGER NOT NULL DEFAULT -1`,

		// schema_meta 记一次性迁移的完成标记。
		//
		// 没有它的话下面那次清空会在**每次启动**执行，看板于是在每次部署后
		// 变空——而"空"与"冷启动"在页面上同形（都是灰色「从未探测」），
		// 没人会立刻发现数据在反复丢。
		`CREATE TABLE IF NOT EXISTS schema_meta (
			key   TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
	}
}

// availV2ResetKey 标记「可用性表已按三元主键重建」。
const availV2ResetKey = "avail_v2_reset"

// resetAvailabilityForV2 把两层时代的可用性数据清空一次。
//
// # 为什么清空而不迁移
//
// 旧记录推断不出真实分组（那时根本没有分组这个概念），留着就得在每个
// 查询里排除 group_id = ”，而它们的分析价值为零：目标站都换了，旧站的
// 可用率说明不了新站的任何事。
//
// # 为什么顺带 DROP 再建 state 表
//
// SQLite 不支持 ALTER 主键，二元主键的旧表加不上 group_id 作为主键成分。
// 既然数据要清空，DROP 再 CREATE 比建新表搬数据简单得多。
//
// # 质量检测的数据一行不动
//
// probe_runs 等表不在此函数触及范围内——那是付费产生的，与本次改造无关。
// 这个函数刻意不接受表名参数，就是为了让它永远只能动这两张表。
func resetAvailabilityForV2(db *sql.DB) error {
	var done string
	err := db.QueryRow(`SELECT value FROM schema_meta WHERE key = ?`, availV2ResetKey).Scan(&done)
	if err == nil {
		return nil // 已执行过
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("读取迁移标记: %w", err)
	}

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("开启清空事务: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// state 表直接重建：旧表可能是二元主键，加不上三元。
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS availability_state`,
		`CREATE TABLE availability_state (
			tier_id           TEXT    NOT NULL,
			group_id          TEXT    NOT NULL DEFAULT '',
			model             TEXT    NOT NULL,
			status            TEXT    NOT NULL,
			consecutive_fails INTEGER NOT NULL DEFAULT 0,
			consecutive_oks   INTEGER NOT NULL DEFAULT 0,
			changed_at        INTEGER NOT NULL,
			updated_at        INTEGER NOT NULL,
			PRIMARY KEY (tier_id, group_id, model)
		)`,
		`DELETE FROM availability_probes`,
	} {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("清空可用性数据: %w", err)
		}
	}

	if _, err := tx.Exec(
		`INSERT INTO schema_meta (key, value) VALUES (?, ?)`, availV2ResetKey, "1"); err != nil {
		return fmt.Errorf("写入迁移标记: %w", err)
	}
	return tx.Commit()
}
