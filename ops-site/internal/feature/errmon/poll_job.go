package errmon

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

const (
	// logTypeError 是官方 log type 中的「错误」类型，只拉这一类。
	logTypeError = 5
	// fetchPageSize 是单次翻页量，官方 GET /api/log/ 单页上限 100。
	fetchPageSize = 100
	// maxFetchPages 是单站单轮最多翻页数，防上游异常返回导致本轮无限翻页。
	maxFetchPages = 50
	// ingestLagSec 是拉取右边界相对当前时间的回退量。
	// 上游日志落库有延迟，若右边界掐到 now，刚发生但尚未写入上游库的日志会被永久跳过。
	ingestLagSec = 10
	// defaultWindowSec 是无游标时（首次运行/空库）的回溯窗口。
	defaultWindowSec = 60
	// maxCatchUpSec 是单轮最大回溯跨度。停机较久后重启时限制补拉范围，
	// 避免一轮拉取几天的日志把上游打满；后续轮次会持续推进游标追平。
	maxCatchUpSec = 3600
)

// PollJob 定时从各业务站拉错误日志入本地库并完成事件归集。
type PollJob struct {
	store     *Store
	upFactory func(stationID string) upstream.Upstream
	stations  *station.Registry
	alertGate *alertGate
	notifier  notify.DingTalk
	baseURL   string // 站外访问基址，拼「快速处理」链接用
	logger    *slog.Logger
	now       func() int64 // 可注入，测试用
}

// NewPollJob 构造拉取任务。notifier 可为 nil（不推告警）；
// baseURL 为空时告警里的「快速处理」退化为相对路径（钉钉里不可点，只作提示）。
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

// runOnce 遍历全部业务站各拉一轮。单站失败只记 log 不中断其他站。
func (j *PollJob) runOnce(ctx context.Context) error {
	if j.stations == nil || j.upFactory == nil {
		return nil
	}
	for _, st := range j.stations.BusinessStations() {
		if !st.ErrmonEnabled() {
			continue
		}
		if err := j.pollStation(ctx, st); err != nil {
			if j.logger != nil {
				j.logger.Warn("errmon: 拉取业务站报错日志失败",
					"station", st.ID, "err", err)
			}
		}
	}
	// 遍历完成后推未处理事件告警（收敛后实际推送量很少）。
	j.pushUnhandledAlerts(ctx)
	return nil
}

// pollStation 拉单个业务站在 [from, to] 窗口内的错误日志。
//
// 窗口取法：右边界 = now - ingestLagSec（留上游落库缓冲）；
// 左边界 = 该站已入库日志的最大 created_at（游标），空库回落到 to - defaultWindowSec。
// 左边界不做 +1 秒偏移，靠 (station_id, src_log_id) 唯一索引兜同秒重复，
// 否则同一秒内的多条日志会被漏掉。
func (j *PollJob) pollStation(ctx context.Context, st station.Station) error {
	to := j.nowSec() - ingestLagSec
	cursor, err := j.store.LatestLogTime(ctx, st.ID)
	if err != nil {
		return err
	}
	from := cursor
	if from <= 0 {
		from = to - defaultWindowSec
	}
	if to-from > maxCatchUpSec {
		from = to - maxCatchUpSec
	}
	if from > to {
		// 游标已超过右边界（时钟回拨或上游有未来时间戳），本轮跳过。
		return nil
	}

	inserted, err := j.ingestWindow(ctx, st.ID, from, to)
	if err != nil {
		return err
	}
	if inserted > 0 && j.logger != nil {
		j.logger.Info("errmon: 报错日志入库",
			"station", st.ID, "inserted", inserted, "from", from, "to", to)
	}
	return nil
}

// ingestWindow 拉某站 [from, to] 窗口内的错误日志并逐条归集，返回新入库条数。
// 定时轮询与手动回溯共用此路径，保证两者的入库与归集语义完全一致。
func (j *PollJob) ingestWindow(ctx context.Context, stationID string, from, to int64) (int, error) {
	up := j.upFactory(stationID)
	if up == nil {
		return 0, nil
	}
	inserted := 0
	for page := 1; page <= maxFetchPages; page++ {
		rows, _, err := up.LogList(ctx, upstream.LogFilter{
			Type: logTypeError, StartSec: from, EndSec: to,
		}, page, fetchPageSize)
		if err != nil {
			return inserted, err
		}
		for _, r := range rows {
			lg := toErrorLog(stationID, r, j.nowSec())
			if shouldIgnoreStatusCode(lg.StatusCode) {
				continue
			}
			ok, err := j.store.IngestLog(ctx, lg)
			if err != nil {
				return inserted, err
			}
			if ok {
				inserted++
			}
		}
		if len(rows) < fetchPageSize {
			break
		}
	}
	return inserted, nil
}

// Backfill 手动回溯指定时间窗内的报错日志，用于联调与补数据。
//
// 与定时轮询完全隔离：不读也不推进游标，不受 maxCatchUpSec 单轮跨度限制，
// 不触发告警推送。定时轮询的窗口推进逻辑保持原样，两者互不影响。
// 复用 ingestWindow 保证入库与事件归集语义和定时轮询完全一致。
//
// 按天切片拉取：一次请求几天的日志会让上游单次扫描过大，切片后逐段推进，
// 单段失败即返回已入库条数与错误，不影响此前已成功的段。
func (j *PollJob) Backfill(ctx context.Context, stationID string, from, to int64) (int, error) {
	if from >= to {
		return 0, fmt.Errorf("时间窗非法: from=%d >= to=%d", from, to)
	}
	const sliceSec = 6 * 3600
	total := 0
	for start := from; start < to; start += sliceSec {
		end := start + sliceSec
		if end > to {
			end = to
		}
		n, err := j.ingestWindow(ctx, stationID, start, end)
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// alertScanLimit 是单轮扫描的未处理事件上限。收敛门控让实际推送量远小于此，
// 但事件积压时（长期无人处置）需要有界，避免一轮里做上千次查询与推送。
const alertScanLimit = 200

// pushUnhandledAlerts 遍历未处理事件，经收敛门控后推告警。
// 已处理/已忽略的事件不在查询范围内，故「处理完就不再发」由过滤条件本身保证。
// 推送失败只记 log、不中断轮询（对齐 userbalance：网络抖动不该挂掉采集）。
func (j *PollJob) pushUnhandledAlerts(ctx context.Context) {
	if j.notifier == nil || j.alertGate == nil {
		return
	}
	// 配置每轮重读，页面改动对下一轮立即生效；读失败按关闭处理（只首报），不阻断首报。
	cfg, err := j.store.GetConfig(ctx)
	if err != nil {
		if j.logger != nil {
			j.logger.Warn("errmon: 读告警配置失败，本轮按关闭再次告警处理", "err", err)
		}
		cfg = Config{}
	}
	events, _, err := j.store.ListEvents(ctx,
		EventFilter{Status: StatusUnhandled}, 1, alertScanLimit)
	if err != nil {
		if j.logger != nil {
			j.logger.Warn("errmon: 读未处理事件失败", "err", err)
		}
		return
	}
	for _, ev := range events {
		if shouldIgnoreStatusCode(ev.StatusCode) {
			continue
		}
		ok, dec := j.alertGate.Allow(ctx, ev, cfg)
		if !ok {
			continue
		}
		if err := j.pushEvent(ctx, ev, dec, cfg); err != nil && j.logger != nil {
			j.logger.Warn("errmon: 推送事件告警失败", "event_id", ev.ID, "err", err)
		}
	}
}

// pushEvent 构造告警文案并推送。dec 携带收敛次序与再次告警的新增条数，cfg 用于渲染再次告警规则。
//
// 令牌/模型/渠道/报错内容取自事件首条日志的快照（error_event 已存这些列），
// 不再回查 error_log——事件表的快照就是「第一个触发者」的现场，正是告警要报的内容。
func (j *PollJob) pushEvent(ctx context.Context, ev Event, dec alertDecision, cfg Config) error {
	// 站点显示名从注册表取；站点已下线（注册表查不到）时回落 station_id，保证告警照发。
	stName := ev.StationID
	if j.stations != nil {
		if st, ok := j.stations.Get(ev.StationID); ok && st.Name != "" {
			stName = st.Name
		}
	}
	md := alert.ErrorEventMarkdown(alert.ErrorEventArgs{
		StationName: stName,
		Token:       tokenLabel(ev.TokenName),
		Model:       fallback(ev.ModelName),
		Channel:     channelLabel(ev.ChannelID, ev.ChannelName),
		Content:     errorLabel(ev.StatusCode, ev.FirstContent),
		FirstSeen:   formatAlertTime(ev.FirstSeen),
		LastSeen:    formatAlertTime(ev.LastSeen),
		LogCount:    ev.LogCount,
		DetailURL:   j.detailURL(ev.ID),
		Seq:         dec.Seq,
		NewLogs:     dec.NewLogs,
		// 关闭再次告警时两项为 0，文案按「仅提醒一次」渲染。
		RealertWindowMin: cfg.RealertWindowMin,
		RealertMinLogs:   cfg.RealertMinLogs,
	})
	return j.notifier.Send(ctx, md)
}

// alertTimeZone 是告警文案的时间展示时区。容器默认 UTC，直接格式化会比国内实际时间
// 少 8 小时，接收方对不上业务站日志的时间。固定东八区而非依赖容器 TZ：
// 告警发给固定的国内运维群，展示口径不该随部署环境漂移。
var alertTimeZone = time.FixedZone("CST", 8*3600)

// formatAlertTime 把 Unix 秒渲染成告警文案里的时间文本；0 或负值返回空串
// （由模板决定省略该行，而不是印出 1970）。
func formatAlertTime(sec int64) string {
	if sec <= 0 {
		return ""
	}
	return time.Unix(sec, 0).In(alertTimeZone).Format("2006-01-02 15:04:05")
}

// detailURL 拼事件详情页链接。baseURL 未配置时返回相对路径——
// 钉钉里不可点，但仍标出该去哪个页面，比留空更有用。
func (j *PollJob) detailURL(eventID int64) string {
	return j.baseURL + "/f/errmon/detail?event=" + strconv.FormatInt(eventID, 10)
}

// tokenLabel 渲染令牌名；公共故障档的事件不含令牌维度，故可能为空。
func tokenLabel(name string) string {
	if name == "" {
		return "—"
	}
	return name
}

// channelLabel 渠道名缺失时回落「#ID」，两者皆无则「—」。
// 渠道名是上游快照，历史事件可能存在名字为空但 ID 有效的情况。
func channelLabel(id int64, name string) string {
	if name != "" {
		return name
	}
	if id > 0 {
		return "#" + strconv.FormatInt(id, 10)
	}
	return "—"
}

// errorLabel 把状态码与报错内容拼成一行；内容过长截断，
// 钉钉 markdown 单行过长会被折行成不可读的一片。
func errorLabel(statusCode int, content string) string {
	const maxLen = 120
	s := content
	if s == "" {
		s = "无报错内容"
	}
	if r := []rune(s); len(r) > maxLen {
		s = string(r[:maxLen]) + "…"
	}
	if statusCode > 0 {
		return strconv.Itoa(statusCode) + " " + s
	}
	return s
}

func fallback(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

// toErrorLog 把上游日志行转本地报错日志，status_code 从 other JSON 解析。
func toErrorLog(stationID string, r upstream.LogRow, nowSec int64) ErrorLog {
	return ErrorLog{
		StationID:         stationID,
		SrcLogID:          r.ID,
		CreatedAt:         r.CreatedAt,
		IngestedAt:        nowSec,
		Username:          r.Username,
		TokenID:           r.TokenID,
		TokenName:         r.TokenName,
		IP:                r.IP,
		ModelName:         r.ModelName,
		ChannelID:         r.ChannelID,
		ChannelName:       r.ChannelName,
		RequestID:         r.RequestID,
		UpstreamRequestID: r.UpstreamRequestID,
		StatusCode:        parseStatusFromOther(r.Other),
		Content:           r.Content,
		Other:             r.Other,
		// 计费/性能字段原样透传，供详情弹窗复用日志归集的卡片渲染。
		LogType:          r.Type,
		Quota:            r.Quota,
		PromptTokens:     r.PromptTokens,
		CompletionTokens: r.CompletionTokens,
		UseTime:          r.UseTime,
		IsStream:         r.IsStream,
		Group:            r.Group,
	}
}
