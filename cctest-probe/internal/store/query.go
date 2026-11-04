package store

import (
	"context"
	"fmt"
	"slices"
)

// LatestPerCombo 返回每个 tier×model 组合的最新一条记录。
//
// 用关联子查询取每组最大 started_at：组合数是档位×模型（当前 8 个），
// 规模很小，不值得为此维护一张"最新状态"冗余表。
func (s *Store) LatestPerCombo(ctx context.Context) ([]Run, error) {
	rows, err := s.db.QueryContext(ctx, runSelectColumns+` FROM probe_runs r
		 WHERE started_at = (
		     SELECT MAX(started_at) FROM probe_runs
		      WHERE tier_id = r.tier_id AND model = r.model
		 )
		 ORDER BY tier_id, model, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("查询各组合最新记录: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanRuns(rows)
}

// LatestScoredPerCombo keeps dashboard cards on their last valid deep result.
// Failed or incomplete attempts remain in history without replacing a score.
func (s *Store) LatestScoredPerCombo(ctx context.Context) ([]Run, error) {
	rows, err := s.db.QueryContext(ctx, runSelectColumns+` FROM probe_runs r
		 WHERE r.id = (
		     SELECT id FROM probe_runs
		      WHERE tier_id=r.tier_id AND model=r.model AND depth=?
		        AND status=? AND total_score IS NOT NULL
		      ORDER BY started_at DESC, id DESC LIMIT 1
		 ) ORDER BY tier_id, model`, DepthDeep, StatusDone)
	if err != nil {
		return nil, fmt.Errorf("查询各组合最近有效评分: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanRuns(rows)
}

// TrendPoints 取某个组合在指定深度下的近期记录，用于趋势图。
//
// depth 是必需参数而非可选：浅测与深测的 total 不可比（浅测的 100 只代表归因
// 一维，深测的 100 是 11 维满分）。把两者混进同一序列会让趋势图得出错误结论，
// 所以查询层就强制分开。
func (s *Store) TrendPoints(ctx context.Context, tierID, model, depth string, limit int) ([]Run, error) {
	if depth == "" {
		return nil, fmt.Errorf("TrendPoints 必须指定 depth：浅测与深测的分数不可混比")
	}
	rows, err := s.db.QueryContext(ctx, runSelectColumns+` FROM probe_runs
		 WHERE tier_id=? AND model=? AND depth=?
		 ORDER BY started_at DESC LIMIT ?`,
		tierID, model, depth, limit)
	if err != nil {
		return nil, fmt.Errorf("查询趋势点: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanRuns(rows)
}

// QualityTrend returns the latest seven successful, scored deep checks in chronological
// order. The lower bound only enforces the public history retention policy.
func (s *Store) QualityTrend(ctx context.Context, tierID, model string, from, to int64) ([]Run, error) {
	rows, err := s.db.QueryContext(ctx, runSelectColumns+` FROM probe_runs
		 WHERE tier_id=? AND model=? AND depth=? AND started_at>=? AND started_at<=?
		   AND status=? AND total_score IS NOT NULL
		 ORDER BY started_at DESC, id DESC LIMIT 7`,
		tierID, model, DepthDeep, from, to, StatusDone)
	if err != nil {
		return nil, fmt.Errorf("查询最近七次质量趋势: %w", err)
	}
	defer func() { _ = rows.Close() }()
	runs, err := scanRuns(rows)
	slices.Reverse(runs)
	return runs, err
}

// RunsByCombo 分页取某组合的历史记录。
//
// before 是游标（取严格早于该时刻的记录），0 表示从最新开始。
// notBefore 是保留窗口下界，0 表示不限；公开页按 public.retention_days 传入，
// 管理员传 0。数据本身不删，只是公开面不回溯那么远。
func (s *Store) RunsByCombo(ctx context.Context, tierID, model string, limit int, before, notBefore int64) ([]Run, error) {
	rows, err := s.db.QueryContext(ctx, runSelectColumns+` FROM probe_runs
		 WHERE tier_id=? AND model=?
		   AND (? = 0 OR started_at < ?)
		   AND (? = 0 OR started_at >= ?)
		 ORDER BY started_at DESC, id DESC LIMIT ?`,
		tierID, model, before, before, notBefore, notBefore, limit)
	if err != nil {
		return nil, fmt.Errorf("查询组合历史: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanRuns(rows)
}

// AllRuns 跨档位分页取全部记录，供管理员的检测历史页使用。
func (s *Store) AllRuns(ctx context.Context, limit int, before, notBefore int64) ([]Run, error) {
	rows, err := s.db.QueryContext(ctx, runSelectColumns+` FROM probe_runs
		 WHERE (? = 0 OR started_at < ?)
		   AND (? = 0 OR started_at >= ?)
		 ORDER BY started_at DESC, id DESC LIMIT ?`,
		before, before, notBefore, notBefore, limit)
	if err != nil {
		return nil, fmt.Errorf("查询全部记录: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanRuns(rows)
}
