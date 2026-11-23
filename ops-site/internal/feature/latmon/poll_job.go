package latmon

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

const (
	// logTypeConsume 是官方 log type 中的「消费」类型。延迟观测只看这一类：
	// 错误日志没有有效的首字/耗时，充值与管理日志根本不是调用。
	logTypeConsume = 2
	// fetchPageSize 是单次翻页量，官方 GET /api/log/ 单页上限 100。
	fetchPageSize = 100
	// maxFetchPages 是单站单轮最多翻页数，防上游异常返回导致本轮无限翻页。
	// 比 errmon 大一档：消费日志量远高于错误日志，一个 5 分钟窗口在繁忙站点上
	// 轻易过千条，翻页上限太小会让占比只按前几页算，判定失真。
	maxFetchPages = 200
	// ingestLagSec 是拉取右边界相对当前时间的回退量。
	// 上游日志落库有延迟，若右边界掐到 now，刚发生但尚未写入上游库的调用会漏采，
	// 而漏采会直接歪曲占比分母。
	ingestLagSec = 10
	// alertScanLimit 是单轮扫描的未处理事件上限。收敛门控让实际推送量远小于此。
	alertScanLimit = 200
	// TickSec 是调度器的固定基准节拍（秒）。
	//
	// 轮询周期是页面可配的，但 jobs.Scheduler 的 Interval 在挂载时就固定了，
	// 改它需要动整个 shell 契约。故这里用固定短节拍唤醒，由 runOnce 自己比对
	// 配置的 poll_sec 决定是否真跑，从而让页面改周期立刻生效而不必重启。
	TickSec = 10
)

// PollJob 定时从各主站拉消费日志，按渠道+模型统计延迟超标占比，
// 越线则归集为延迟事件并推钉钉。
type PollJob struct {
	store     *Store
	upFactory func(stationID string) upstream.Upstream
	stations  *station.Registry
	alertGate *alertGate
	notifier  notify.DingTalk
	baseURL   string // 站外访问基址，拼「查看详情」链接用
	logger    *slog.Logger
	now       func() int64 // 可注入，测试用

	// lastRunSec 是上次真正执行判定的时刻，供 Tick 按配置周期节流。
	// 只被调度器单 goroutine 读写（jobs.Scheduler 每 job 一协程），无需加锁。
	lastRunSec int64
}

// Tick 是调度器的入口：按固定基准节拍被唤醒，比对配置的 poll_sec 决定是否真跑。
// 未到点直接返回 nil，代价只是一次配置表读取。
func (j *PollJob) Tick(ctx context.Context) error {
	cfg, err := j.store.GetConfig(ctx)
	if err != nil {
		cfg = DefaultConfig()
	}
	now := j.nowSec()
	if j.lastRunSec > 0 && now-j.lastRunSec < int64(cfg.PollSec) {
		return nil
	}
	j.lastRunSec = now
	return j.runOnce(ctx)
}

// NewPollJob 构造拉取任务。notifier 可为 nil（不推告警）；
// baseURL 为空时告警里的链接退化为相对路径（钉钉里不可点，只作提示）。
func NewPollJob(store *Store, upFactory func(string) upstream.Upstream,
	stations *station.Registry, notifier notify.DingTalk, baseURL string,
	logger *slog.Logger) *PollJob {
	return &PollJob{
		store:     store,
		upFactory: upFactory,
		stations:  stations,
		alertGate: newAlertGate(store, logger),
		notifier:  notifier,
		baseURL:   baseURL,
		logger:    logger,
	}
}

func (j *PollJob) nowSec() int64 {
	if j.now != nil {
		return j.now()
	}
	return time.Now().Unix()
}

// runOnce 遍历全部主站各判定一轮。单站失败只记 log 不中断其他站。
//
// 站点范围是 MainStations 而非 errmon 的 BusinessStations：延迟观测要看主站
// 实际转发给上游渠道的耗时，业务站日志里的渠道是主站而非真实上游渠道。
func (j *PollJob) runOnce(ctx context.Context) error {
	if j.stations == nil || j.upFactory == nil {
		return nil
	}
	cfg, err := j.store.GetConfig(ctx)
	if err != nil {
		// 读配置失败不能跳过整轮：回落默认阈值继续判定，否则配置表一坏就彻底失明。
		if j.logger != nil {
			j.logger.Warn("latmon: 读配置失败，本轮用默认阈值", "err", err)
		}
		cfg = DefaultConfig()
	}
	for _, st := range j.stations.MainStations() {
		if !st.LatmonEnabled() {
			continue
		}
		if err := j.pollStation(ctx, st, cfg); err != nil {
			if j.logger != nil {
				j.logger.Warn("latmon: 拉取主站消费日志失败", "station", st.ID, "err", err)
			}
		}
	}
	j.pushUnhandledAlerts(ctx, cfg)
	return nil
}

// pollStation 判定单个主站在最近一个窗口内的延迟表现。
//
// 窗口固定为 [to-WindowSec, to]，to = now - ingestLagSec。不用游标推进：
// 占比是「最近 N 分钟」这个滑动窗口上的瞬时观测量，必须每轮重扫完整窗口才算得准。
// 游标只在 errmon 那种「逐条日志不重不漏」的语义下有意义，这里重扫的成本由
// 样本表的唯一索引消化（重复样本不重复计数）。
func (j *PollJob) pollStation(ctx context.Context, st station.Station, cfg Config) error {
	up := j.upFactory(st.ID)
	if up == nil {
		return nil
	}
	to := j.nowSec() - ingestLagSec
	from := to - int64(cfg.WindowSec)
	if from >= to {
		return nil
	}

	groups, err := j.collectWindow(ctx, up, st.ID, from, to, cfg)
	if err != nil {
		return err
	}
	if err := j.store.SaveCursor(ctx, st.ID, to, j.nowSec()); err != nil && j.logger != nil {
		// 游标只用于页面展示「上次判定到几点」，写失败不影响判定，记 log 即可。
		j.logger.Warn("latmon: 游标写入失败", "station", st.ID, "err", err)
	}

	for _, g := range groups {
		if !g.Breached(cfg.MinSamples, cfg.RatioPct) {
			continue
		}
		b := Breach{
			StationID:   st.ID,
			ChannelID:   g.ChannelID,
			ChannelName: g.ChannelName,
			ModelName:   g.ModelName,
			ThresholdMs: cfg.ThresholdMs,
			RatioPct:    g.RatioPct(),
			SampleTotal: g.Total,
			SampleHit:   g.Hit,
			Samples:     g.Samples,
		}
		eventID, inserted, err := j.store.IngestBreach(ctx, b, j.nowSec())
		if err != nil {
			return err
		}
		if j.logger != nil {
			j.logger.Info("latmon: 延迟越线",
				"station", st.ID, "channel", g.ChannelID, "model", g.ModelName,
				"ratio", g.RatioPct(), "hit", g.Hit, "total", g.Total,
				"event", eventID, "new_samples", inserted)
		}
	}
	return nil
}

// collectWindow 翻页拉完整窗口，按 station|channel|model 聚合成组统计。
//
// 必须先拉全窗口再聚合，不能边拉边判定：占比的分母是整个窗口的有效样本数，
// 只看一页算出的比例毫无意义。
func (j *PollJob) collectWindow(ctx context.Context, up upstream.Upstream,
	stationID string, from, to int64, cfg Config) ([]GroupStat, error) {
	byKey := map[string]*GroupStat{}
	for page := 1; page <= maxFetchPages; page++ {
		rows, _, err := up.LogList(ctx, upstream.LogFilter{
			Type: logTypeConsume, StartSec: from, EndSec: to,
		}, page, fetchPageSize)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			latency, ok := latencyOf(r)
			if !ok {
				// 无有效延迟观测值（流式断流哨兵、非流式缺耗时）：既不计分母也不计命中。
				continue
			}
			key := mergeKeyOf(stationID, r.ChannelID, r.ModelName)
			g := byKey[key]
			if g == nil {
				g = &GroupStat{
					StationID: stationID, ChannelID: r.ChannelID,
					ChannelName: r.ChannelName, ModelName: r.ModelName,
				}
				byKey[key] = g
			}
			// 渠道名可能只在部分行有值，补一次避免事件上渠道名为空。
			if g.ChannelName == "" && r.ChannelName != "" {
				g.ChannelName = r.ChannelName
			}
			g.Total++
			if latency < cfg.ThresholdMs {
				continue
			}
			g.Hit++
			if r.IsStream {
				g.StreamHit++
			}
			g.Samples = append(g.Samples, Sample{
				StationID: stationID, SrcLogID: r.ID, CreatedAt: r.CreatedAt,
				Username: r.Username, TokenID: r.TokenID, TokenName: r.TokenName,
				ModelName: r.ModelName, ChannelID: r.ChannelID, ChannelName: r.ChannelName,
				RequestID: r.RequestID, LatencyMs: latency, IsStream: r.IsStream,
				Group: r.Group,
			})
		}
		if len(rows) < fetchPageSize {
			break
		}
	}
	out := make([]GroupStat, 0, len(byKey))
	for _, g := range byKey {
		out = append(out, *g)
	}
	return out, nil
}

// pushUnhandledAlerts 遍历未处理事件，经收敛门控后推钉钉告警。
func (j *PollJob) pushUnhandledAlerts(ctx context.Context, cfg Config) {
	if j.notifier == nil || j.alertGate == nil {
		return
	}
	events, _, err := j.store.ListEvents(ctx,
		EventFilter{Status: StatusUnhandled}, 1, alertScanLimit)
	if err != nil {
		if j.logger != nil {
			j.logger.Warn("latmon: 扫描未处理事件失败", "err", err)
		}
		return
	}
	for _, ev := range events {
		ok, seq := j.alertGate.Allow(ctx, ev.ID)
		if !ok {
			continue
		}
		if err := j.notifier.Send(ctx, j.alertMarkdown(ev, cfg, seq)); err != nil && j.logger != nil {
			j.logger.Warn("latmon: 钉钉告警发送失败", "event_id", ev.ID, "err", err)
		}
	}
}

// alertMarkdown 渲染单条延迟事件的告警文案。
func (j *PollJob) alertMarkdown(ev Event, cfg Config, seq int) string {
	return alert.LatencyEventMarkdown(alert.LatencyEventArgs{
		StationName:  j.stationName(ev.StationID),
		Channel:      channelLabel(ev.ChannelID, ev.ChannelName),
		Model:        ev.ModelName,
		ThresholdMs:  ev.ThresholdMs,
		RatioPct:     ev.RatioPct,
		SampleHit:    ev.SampleHit,
		SampleTotal:  ev.SampleTotal,
		MaxLatencyMs: ev.MaxLatencyMs,
		AvgLatencyMs: ev.AvgLatencyMs,
		HitCount:     ev.HitCount,
		StreamHits:   ev.StreamHits,
		NonStreamHit: ev.NonStreamHit,
		WindowSec:    cfg.WindowSec,
		FirstSeen:    formatAlertTime(ev.FirstSeen),
		LastSeen:     formatAlertTime(ev.LastSeen),
		DetailURL:    fmt.Sprintf("%s/f/latmon/?event=%d", j.baseURL, ev.ID),
		Seq:          seq,
	})
}

// stationName 把站点 id 换成展示名；查不到时退回 id（告警里有个标识总比空着好）。
func (j *PollJob) stationName(stationID string) string {
	if j.stations == nil {
		return stationID
	}
	if st, ok := j.stations.Get(stationID); ok && st.Name != "" {
		return st.Name
	}
	return stationID
}

// channelLabel 拼「名称(id)」；名称缺失时只给 id。
func channelLabel(id int64, name string) string {
	if name == "" {
		return fmt.Sprintf("#%d", id)
	}
	return fmt.Sprintf("%s(#%d)", name, id)
}

// alertTimeZone 是告警文案的时间展示时区。容器默认 UTC，直接格式化会比国内实际
// 时间少 8 小时，接收方会据此误判故障发生时刻。与 errmon 同一处理。
var alertTimeZone = time.FixedZone("CST", 8*3600)

// formatAlertTime 把 Unix 秒渲染成告警文案里的时间文本；0 或负值返回空串。
func formatAlertTime(sec int64) string {
	if sec <= 0 {
		return ""
	}
	return time.Unix(sec, 0).In(alertTimeZone).Format("2006-01-02 15:04:05")
}
