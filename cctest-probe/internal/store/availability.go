package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// 探针结果的四态。与 internal/availability.Outcome 的取值一一对应——
// 那边是领域类型，这边是存储契约，刻意不共用一个类型：让 store 不依赖
// availability 包，否则 availability 要读历史数据就会成环。
const (
	OutcomeOK             = "ok"
	OutcomeHTTPError      = "http_error"
	OutcomeBadResponse    = "bad_response"
	OutcomeTransportError = "transport_error"
)

// 探针来源。两者都计入状态机（spec §7.1.1），区分只为排障。
const (
	ProbeSourceScheduled = "scheduled"
	ProbeSourceManual    = "manual"
)

// RoundProbeSide 标记该轮判为探针侧异常（同轮 >= 2 个组合全部连不上）。
// 正常轮的 round_verdict 为空串。
//
// 这一列决定了失败的归属：正常轮的 transport_error 是目标站失败（客户
// 确实用不了），探针侧轮的则是我们自己的网络问题，不该计入客户看到的
// 可用率，也不该标红。
const RoundProbeSide = "probe_side"

// 可用性状态机的三态。
const (
	// StatusUp 正常。
	StatusUp = "up"
	// StatusDown 已连续失败达到阈值。
	StatusDown = "down"
	// StatusUnknown 还没攒够判定所需的样本，或探针侧自身异常。
	// 与 down 分开是因为"不知道"和"确实挂了"在页面上必须显示成两回事。
	StatusUnknown = "unknown"
)

// Probe 是一条可用性探针记录。
type Probe struct {
	ID     int64
	TierID string
	// GroupID 是分组（一条上游线路）的结构化短名，如 tier1-g1。
	//
	// 同一个模型在不同分组里绑不同上游渠道，可用性彼此独立——没有这一列
	// 就无法区分它们，看板会显示最后写入的那个分组的状态。
	GroupID  string
	Model    string
	Provider string

	Outcome string
	// HTTPStatus 传输层失败时为 0。
	HTTPStatus   int
	LatencyMs    int64
	ErrorMessage string
	Source       string
	// RoundVerdict 空串 = 正常轮，RoundProbeSide = 探针侧异常轮。
	RoundVerdict string

	ProbedAt int64
}

// ProbeState 是一个组合的当前可用性状态。
type ProbeState struct {
	TierID  string
	GroupID string
	Model   string
	Status  string

	ConsecutiveFails int
	ConsecutiveOKs   int

	// ChangedAt 状态翻转时刻，用于"已故障多久"。
	ChangedAt int64
	// UpdatedAt 最后一次探针时刻，用于判断调度器是否还在跑。
	UpdatedAt int64
}

// UptimeStats 是一个组合在某时间窗内的可用率统计。
type UptimeStats struct {
	// Total 计入可用率的样本数（已排除探针侧失败）。
	// 为 0 表示没数据——调用方必须据此区分"没数据"与"真的 0%"，
	// 后者在页面上显示成"全挂"，而前者只是还没攒够样本。
	Total   int
	OKCount int
	// UptimePercent Total 为 0 时为 0，调用方应先看 Total。
	UptimePercent float64
	// ProbeSideCount 被排除的探针侧失败数。不计入可用率但要让运维看见——
	// 这个数字高说明我们自己的监控有问题。
	ProbeSideCount int
}

// InsertProbe 写入一条探针记录，返回自增 id。
func (s *Store) InsertProbe(ctx context.Context, p *Probe) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO availability_probes
			(tier_id, group_id, model, provider, outcome, http_status, latency_ms,
			 error_message, source, round_verdict, probed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.TierID, p.GroupID, p.Model, p.Provider, p.Outcome, p.HTTPStatus,
		p.LatencyMs, p.ErrorMessage, p.Source, p.RoundVerdict, p.ProbedAt)
	if err != nil {
		return 0, fmt.Errorf("写入探针记录: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("取探针记录 id: %w", err)
	}
	return id, nil
}

const probeColumns = `id, tier_id, group_id, model, provider, outcome, http_status,
	latency_ms, error_message, source, round_verdict, probed_at`

func scanProbe(sc interface{ Scan(...any) error }) (Probe, error) {
	var p Probe
	err := sc.Scan(&p.ID, &p.TierID, &p.GroupID, &p.Model, &p.Provider, &p.Outcome,
		&p.HTTPStatus, &p.LatencyMs, &p.ErrorMessage, &p.Source,
		&p.RoundVerdict, &p.ProbedAt)
	return p, err
}

// ProbeByID 按 id 取一条探针记录。
func (s *Store) ProbeByID(ctx context.Context, id int64) (*Probe, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+probeColumns+` FROM availability_probes WHERE id = ?`, id)
	p, err := scanProbe(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("探针记录 %d 不存在", id)
	}
	if err != nil {
		return nil, fmt.Errorf("读取探针记录 %d: %w", id, err)
	}
	return &p, nil
}

// LatestProbePerCombo 返回每个 (tier, group, model) 组合的最新一条探针记录。
//
// 用窗口函数而非 GROUP BY + MAX：后者在 SQLite 里取"最大行的其余列"
// 依赖非标准行为，换个引擎或版本就可能返回任意行。
func (s *Store) LatestProbePerCombo(ctx context.Context) ([]Probe, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+probeColumns+` FROM (
			SELECT *, ROW_NUMBER() OVER (
				PARTITION BY tier_id, group_id, model ORDER BY probed_at DESC, id DESC
			) AS rn
			FROM availability_probes
		) WHERE rn = 1
		ORDER BY tier_id, group_id, model`)
	if err != nil {
		return nil, fmt.Errorf("查询各组合最新探针: %w", err)
	}
	return collectProbes(rows)
}

// ProbesByCombo 按组合倒序取探针记录。notBefore 为 0 表示不限下界。
func (s *Store) ProbesByCombo(ctx context.Context, tierID, groupID, model string, limit int, notBefore int64) ([]Probe, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+probeColumns+` FROM availability_probes
		WHERE tier_id = ? AND group_id = ? AND model = ? AND (? = 0 OR probed_at >= ?)
		ORDER BY probed_at DESC, id DESC
		LIMIT ?`, tierID, groupID, model, notBefore, notBefore, limit)
	if err != nil {
		return nil, fmt.Errorf("查询组合 %s/%s/%s 的探针: %w", tierID, groupID, model, err)
	}
	return collectProbes(rows)
}

func collectProbes(rows *sql.Rows) ([]Probe, error) {
	defer func() { _ = rows.Close() }()
	var out []Probe
	for rows.Next() {
		p, err := scanProbe(rows)
		if err != nil {
			return nil, fmt.Errorf("扫描探针记录: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历探针记录: %w", err)
	}
	return out, nil
}

// UptimeStatsPerCombo 一次查出全部组合的可用率统计。
//
// 看板首屏要每个组合的可用率。逐个调 UptimeStats 是 N+1：8 个组合就是
// 8 次聚合扫描，而这是个公开免鉴权端点且嵌入页每分钟自刷，单次请求放大
// 成 N 次全表聚合构成一个廉价的放大面。
//
// 返回 map 的键由 ComboKey 拼。没有任何探针记录的组合不出现在结果里，
// 调用方取到零值即"没数据"。
func (s *Store) UptimeStatsPerCombo(ctx context.Context, notBefore int64) (map[string]UptimeStats, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT tier_id, group_id, model,
			COALESCE(SUM(CASE WHEN round_verdict != ? THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN round_verdict != ? AND outcome = ? THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN round_verdict =  ? THEN 1 ELSE 0 END), 0)
		FROM availability_probes
		WHERE (? = 0 OR probed_at >= ?)
		GROUP BY tier_id, group_id, model`,
		RoundProbeSide, RoundProbeSide, OutcomeOK, RoundProbeSide,
		notBefore, notBefore)
	if err != nil {
		return nil, fmt.Errorf("批量统计可用率: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := map[string]UptimeStats{}
	for rows.Next() {
		var tierID, groupID, model string
		var st UptimeStats
		if err := rows.Scan(&tierID, &groupID, &model, &st.Total, &st.OKCount, &st.ProbeSideCount); err != nil {
			return nil, fmt.Errorf("扫描可用率统计: %w", err)
		}
		if st.Total > 0 {
			st.UptimePercent = float64(st.OKCount) / float64(st.Total) * 100
		}
		out[ComboKey(tierID, groupID, model)] = st
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历可用率统计: %w", err)
	}
	return out, nil
}

// UptimeStats 统计一个组合在 notBefore 之后的可用率。notBefore 为 0 表示全部。
//
// 排除分母的判据是 **round_verdict 而非 outcome**：只有被判为探针侧异常
// 的那些轮才是"我们自己的网络问题"，正常轮里的 transport_error 是实打实
// 的目标站失败——客户此刻连不上，这正是要统计的东西。
//
// 按 outcome 排除（曾经的写法）会让目标站连不上这一整类故障永久不进
// 分母，可用率显示 100% 或无数据，而服务其实是挂的。
func (s *Store) UptimeStats(ctx context.Context, tierID, groupID, model string, notBefore int64) (UptimeStats, error) {
	var st UptimeStats
	// COALESCE 不可省：窗口内零行时 SUM 返回 NULL 而非 0，扫进 int 会报
	// "converting NULL to int"。而"没数据"恰恰是最常走到的分支——
	// 新加的模型、刚清理完的库、刚重启的服务都会落在这里。
	err := s.db.QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN round_verdict != ? THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN round_verdict != ? AND outcome = ? THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN round_verdict =  ? THEN 1 ELSE 0 END), 0)
		FROM availability_probes
		WHERE tier_id = ? AND group_id = ? AND model = ? AND (? = 0 OR probed_at >= ?)`,
		RoundProbeSide, RoundProbeSide, OutcomeOK, RoundProbeSide,
		tierID, groupID, model, notBefore, notBefore,
	).Scan(&st.Total, &st.OKCount, &st.ProbeSideCount)
	if err != nil {
		return UptimeStats{}, fmt.Errorf("统计组合 %s/%s/%s 的可用率: %w", tierID, groupID, model, err)
	}
	if st.Total > 0 {
		st.UptimePercent = float64(st.OKCount) / float64(st.Total) * 100
	}
	return st, nil
}

// DeleteProbesBefore 删除 before 之前的探针记录，返回删除行数。
//
// 只碰 availability_probes。probe_runs 一行不删——那是付费产生的质量检测
// 历史，删掉不可恢复；探针数据删了下一分钟就重新攒上。
func (s *Store) DeleteProbesBefore(ctx context.Context, before int64) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM availability_probes WHERE probed_at < ?`, before)
	if err != nil {
		return 0, fmt.Errorf("清理过期探针记录: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("取清理行数: %w", err)
	}
	return n, nil
}

// DeleteGroupData 删除一个分组的全部探针记录与状态行，返回删除的记录数。
//
// 两张表必须在同一个事务里清：只删 probes 会留下孤儿 state 行，看板以
// 配置为骨架读 state，于是该分组会显示一个永不更新的旧状态而没有任何
// 历史能解释它；只删 state 则下一次探测会从零重新累计连败，把一条已知
// 故障的线路洗成 unknown。
//
// 返回的是 probes 的行数而非两表之和：对管理员有意义的是"删掉了多少条
// 历史记录"，state 行数恒等于组合数，混进总数只会让这个数字说不清。
//
// 不可逆。调用方须在 UI 上二次确认。
func (s *Store) DeleteGroupData(ctx context.Context, tierID, groupID string) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("开启事务: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx,
		`DELETE FROM availability_probes WHERE tier_id = ? AND group_id = ?`, tierID, groupID)
	if err != nil {
		return 0, fmt.Errorf("清除分组 %s/%s 的探针记录: %w", tierID, groupID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("取清除行数: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM availability_state WHERE tier_id = ? AND group_id = ?`, tierID, groupID); err != nil {
		return 0, fmt.Errorf("清除分组 %s/%s 的状态: %w", tierID, groupID, err)
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("提交清除分组 %s/%s: %w", tierID, groupID, err)
	}
	return n, nil
}

// UpsertProbeState 写入或更新一个组合的当前状态。
func (s *Store) UpsertProbeState(ctx context.Context, st *ProbeState) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO availability_state
			(tier_id, group_id, model, status, consecutive_fails, consecutive_oks, changed_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(tier_id, group_id, model) DO UPDATE SET
			status            = excluded.status,
			consecutive_fails = excluded.consecutive_fails,
			consecutive_oks   = excluded.consecutive_oks,
			changed_at        = excluded.changed_at,
			updated_at        = excluded.updated_at`,
		st.TierID, st.GroupID, st.Model, st.Status, st.ConsecutiveFails, st.ConsecutiveOKs,
		st.ChangedAt, st.UpdatedAt)
	if err != nil {
		return fmt.Errorf("写入组合 %s/%s/%s 的状态: %w", st.TierID, st.GroupID, st.Model, err)
	}
	return nil
}

const stateColumns = `tier_id, group_id, model, status, consecutive_fails,
	consecutive_oks, changed_at, updated_at`

func scanState(sc interface{ Scan(...any) error }) (ProbeState, error) {
	var st ProbeState
	err := sc.Scan(&st.TierID, &st.GroupID, &st.Model, &st.Status, &st.ConsecutiveFails,
		&st.ConsecutiveOKs, &st.ChangedAt, &st.UpdatedAt)
	return st, err
}

// ProbeState 取一个组合的当前状态。组合还没有状态时返回 nil, nil——
// "还没探测过"是正常情况（新加的模型），不是错误。
func (s *Store) ProbeState(ctx context.Context, tierID, groupID, model string) (*ProbeState, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+stateColumns+` FROM availability_state
		 WHERE tier_id = ? AND group_id = ? AND model = ?`,
		tierID, groupID, model)
	st, err := scanState(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取组合 %s/%s/%s 的状态: %w", tierID, groupID, model, err)
	}
	return &st, nil
}

// AllProbeStates 返回全部组合的当前状态。
func (s *Store) AllProbeStates(ctx context.Context) ([]ProbeState, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+stateColumns+` FROM availability_state ORDER BY tier_id, group_id, model`)
	if err != nil {
		return nil, fmt.Errorf("查询全部组合状态: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []ProbeState
	for rows.Next() {
		st, err := scanState(rows)
		if err != nil {
			return nil, fmt.Errorf("扫描组合状态: %w", err)
		}
		out = append(out, st)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历组合状态: %w", err)
	}
	return out, nil
}

// ComboKey 拼 (档位, 分组, 模型) 的字符串键。
//
// 这是键拼接的**唯一出口**：UptimeStatsPerCombo 的 map 键、看板的查找、
// 调度器的去重键三处用的是同一拼法，各写一遍必然漂移——而漂移的表现是
// 看板查不到统计（显示「—」）或去重误挡，两者都不会报错。
func ComboKey(tierID, groupID, model string) string {
	return tierID + "|" + groupID + "|" + model
}
