package logsync

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

const (
	// fetchPageSize 是单次翻页量，官方 GET /api/log/ 单页上限 100
	// （主站 common.GetPageQuery 硬性 cap）。
	fetchPageSize = 100
	// maxFetchPages 是单个窗口最多翻页数。窗口内条数超过
	// maxFetchPages*fetchPageSize 时会触发窗口二分收缩，见 syncWindow。
	maxFetchPages = 50
	// windowSafeTotal 是单窗口可安全拉完的条数上限（maxFetchPages*fetchPageSize 的一半，
	// 留足余量应对拉取期间新日志涌入导致 total 增长）。
	// 超过则二分收缩窗口——官方按 created_at DESC 排序，翻页截断丢弃的是最老的数据，
	// 而游标推进到窗口右界，被丢弃的区间将永久不再拉取，即静默丢数据。
	windowSafeTotal = maxFetchPages * fetchPageSize / 2
	// minWindowSec 是二分收缩的下限。收缩到 1 秒仍超限说明单秒内日志量极大，
	// 此时接受截断并告警：继续收缩已无意义（窗口无法小于 1 秒）。
	minWindowSec = 1
	// ingestLagSec 是拉取右边界相对当前时间的回退量。
	// 上游日志落库有延迟，右边界掐到 now 会让「刚发生但尚未写入上游库」的日志被永久跳过。
	ingestLagSec = 10
	// overlapSec 是每轮左边界相对游标的回退量（重叠窗口）。
	// 覆盖上游落库延迟导致的迟到日志与时钟抖动，重复投递由目标站
	// (site, request_id) 幂等去重，故重叠是安全的。
	overlapSec = 60
	// defaultWindowSec 是首次运行（游标为 0）时的回溯窗口。
	// 取值保守：新建规则默认只补最近 5 分钟，需要更早的历史由人工 ResetCursor 指定。
	defaultWindowSec = 300
	// maxCatchUpSec 是单轮最大回溯跨度。停机较久后重启时限制补拉范围，
	// 避免一轮拉取几天的日志把上游打满；后续轮次会持续推进游标追平。
	maxCatchUpSec = 3600
)

// SyncJob 定时按规则把源站日志归档到目标站。
type SyncJob struct {
	store     *Store
	upFactory func(stationID string) upstream.Upstream
	stations  *station.Registry
	logger    *slog.Logger
	now       func() int64 // 可注入，测试用
}

// NewSyncJob 构造同步任务。
func NewSyncJob(store *Store, upFactory func(string) upstream.Upstream,
	stations *station.Registry, logger *slog.Logger) *SyncJob {
	return &SyncJob{store: store, upFactory: upFactory, stations: stations, logger: logger}
}

func (j *SyncJob) nowSec() int64 {
	if j.now != nil {
		return j.now()
	}
	return time.Now().Unix()
}

// runOnce 遍历启用中的规则各同步一轮。单条规则失败只记 log 与 last_error，不中断其他规则。
func (j *SyncJob) runOnce(ctx context.Context) error {
	if j.upFactory == nil {
		return nil
	}
	rules, err := j.store.ListEnabledRules(ctx)
	if err != nil {
		return err
	}
	for _, r := range rules {
		if _, err := j.SyncRule(ctx, r); err != nil {
			if markErr := j.store.MarkFailed(ctx, r.ID, err.Error()); markErr != nil && j.logger != nil {
				j.logger.Warn("logsync: 记录失败状态失败", "rule", r.ID, "err", markErr)
			}
			if j.logger != nil {
				j.logger.Warn("logsync: 同步失败",
					"rule", r.ID, "src", r.SrcStation, "dst", r.DstStation, "err", err)
			}
		}
	}
	return nil
}

// SyncRule 同步单条规则一轮，返回本轮统计。定时轮询与手动触发共用此路径，
// 保证两者的窗口计算、幂等与游标推进语义完全一致。
//
// 窗口取法：
//   - 右边界 = now - ingestLagSec（留上游落库缓冲）
//   - 左边界 = cursor - overlapSec（重叠窗口，靠目标站幂等去重）；
//     cursor 为 0 时回落 to - defaultWindowSec
//   - 跨度超过 maxCatchUpSec 时截到该上限，后续轮次继续追平
func (j *SyncJob) SyncRule(ctx context.Context, r Rule) (SyncStat, error) {
	up, dst, err := j.endpoints(r)
	if err != nil {
		return SyncStat{}, err
	}

	to := j.nowSec() - ingestLagSec
	from := r.CursorSec - overlapSec
	if r.CursorSec <= 0 {
		from = to - defaultWindowSec
	}
	if to-from > maxCatchUpSec {
		from = to - maxCatchUpSec
	}
	if from > to {
		// 游标已超过右边界（时钟回拨或上游有未来时间戳），本轮无事可做。
		return SyncStat{FromSec: from, ToSec: to}, nil
	}

	stat, err := j.syncWindow(ctx, r, up, dst, from, to)
	if err != nil {
		return stat, err
	}

	// 空窗期也要推进游标到 to：否则每轮都会重扫同一段空区间，
	// 且 maxCatchUpSec 会让左边界永远停在 to-maxCatchUpSec 无法前进。
	if err := j.store.AdvanceCursor(ctx, r.ID, to, stat.Inserted); err != nil {
		return stat, err
	}
	if stat.Inserted > 0 && j.logger != nil {
		j.logger.Info("logsync: 日志归档完成",
			"rule", r.ID, "src", r.SrcStation, "dst", r.DstStation,
			"fetched", stat.Fetched, "inserted", stat.Inserted, "skipped", stat.Skipped,
			"from", from, "to", to)
	}
	return stat, nil
}

// endpoints 解析规则两端的上游客户端，并校验站点存在。
func (j *SyncJob) endpoints(r Rule) (src upstream.Upstream, dst upstream.Upstream, err error) {
	if j.upFactory == nil {
		return nil, nil, errors.New("上游客户端工厂未注入")
	}
	if j.stations != nil {
		if _, ok := j.stations.Get(r.SrcStation); !ok {
			return nil, nil, fmt.Errorf("源站 %s 不存在或已删除", r.SrcStation)
		}
		if _, ok := j.stations.Get(r.DstStation); !ok {
			return nil, nil, fmt.Errorf("目标站 %s 不存在或已删除", r.DstStation)
		}
	}
	src = j.upFactory(r.SrcStation)
	dst = j.upFactory(r.DstStation)
	if src == nil || dst == nil {
		return nil, nil, errors.New("无法取得源站或目标站的上游客户端")
	}
	return src, dst, nil
}

// syncWindow 同步 [from, to] 窗口，必要时二分收缩以避免分页截断丢数据。
//
// 官方 GET /api/log/ 按 created_at DESC 排序且单页上限 100 条，翻页数有上限。
// 若窗口内条数超过 windowSafeTotal，直接翻页会因页数耗尽而丢掉最老的那批，
// 同时游标推进到 to，导致被丢区间永久不再拉取。故先探一次 total：
// 超限则把窗口对半切，先同步左半再同步右半，递归到每段都在安全范围内。
func (j *SyncJob) syncWindow(ctx context.Context, r Rule, src, dst upstream.Upstream,
	from, to int64) (SyncStat, error) {
	stat := SyncStat{FromSec: from, ToSec: to}

	// 第一页顺带拿到 total，避免为探量多发一次请求。
	rows, total, err := src.LogList(ctx, upstream.LogFilter{
		Type: r.LogType, StartSec: from, EndSec: to,
	}, 1, fetchPageSize)
	if err != nil {
		return stat, fmt.Errorf("拉取源站日志失败: %w", err)
	}

	if total > windowSafeTotal && to-from > minWindowSec {
		mid := from + (to-from)/2
		left, err := j.syncWindow(ctx, r, src, dst, from, mid)
		stat.Fetched += left.Fetched
		stat.Inserted += left.Inserted
		stat.Skipped += left.Skipped
		if err != nil {
			return stat, err
		}
		// 右半从 mid+1 起，避免 mid 这一秒被两段重复拉取（幂等虽能兜底，但白跑请求）。
		right, err := j.syncWindow(ctx, r, src, dst, mid+1, to)
		stat.Fetched += right.Fetched
		stat.Inserted += right.Inserted
		stat.Skipped += right.Skipped
		return stat, err
	}

	if total > windowSafeTotal && j.logger != nil {
		// 已收缩到最小窗口仍超限：单秒日志量超过可翻页容量，接受截断并告警。
		j.logger.Warn("logsync: 单秒日志量超出可拉取上限，本段可能截断",
			"rule", r.ID, "sec", from, "total", total, "limit", windowSafeTotal)
	}

	for page := 1; page <= maxFetchPages; page++ {
		if page > 1 {
			rows, _, err = src.LogList(ctx, upstream.LogFilter{
				Type: r.LogType, StartSec: from, EndSec: to,
			}, page, fetchPageSize)
			if err != nil {
				return stat, fmt.Errorf("拉取源站日志失败: %w", err)
			}
		}
		if len(rows) == 0 {
			break
		}
		stat.Fetched += len(rows)

		inserted, skipped, err := j.pushRows(ctx, r, dst, rows)
		stat.Inserted += inserted
		stat.Skipped += skipped
		if err != nil {
			return stat, err
		}
		if len(rows) < fetchPageSize {
			break
		}
	}
	return stat, nil
}

// pushRows 把一页日志按 LogBatchMaxSize 分批投递到目标站。
func (j *SyncJob) pushRows(ctx context.Context, r Rule, dst upstream.Upstream,
	rows []upstream.LogRow) (inserted, skipped int, err error) {
	prepared := make([]upstream.LogRow, 0, len(rows))
	for _, row := range rows {
		// 幂等键首选 (site, source_id)，source_id 取源站主键。仅当源站 ID 不可信
		// （ClickHouse 的展示序号）时才回落 request_id，此时它不能为空——
		// 两者皆缺则该条无法去重，重叠窗口会反复写入。
		if (row.ID <= 0 || row.IDIsDisplayOnly) && row.RequestID == "" {
			skipped++
			continue
		}
		// site 为空说明源站未配 SITE_NAME，用源站 id 兜底，
		// 保证目标站侧幂等键始终有值（主站会拒绝 site 为空的条目）。
		if row.Site == "" {
			row.Site = r.SrcStation
		}
		prepared = append(prepared, row)
	}
	if len(prepared) == 0 {
		return 0, skipped, nil
	}

	for start := 0; start < len(prepared); start += upstream.LogBatchMaxSize {
		end := start + upstream.LogBatchMaxSize
		if end > len(prepared) {
			end = len(prepared)
		}
		ins, skip, err := dst.LogBatchInsert(ctx, prepared[start:end])
		inserted += ins
		skipped += skip
		if err != nil {
			return inserted, skipped, fmt.Errorf("写入目标站失败: %w", err)
		}
	}
	return inserted, skipped, nil
}
