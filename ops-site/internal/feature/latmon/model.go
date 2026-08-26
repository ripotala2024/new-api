package latmon

import (
	"encoding/json"
	"fmt"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// 事件处置状态。与 errmon 三态一致：未处理 / 已处理 / 不需要处理，
// 后两者都不再累加新样本，差别只在语义。
const (
	StatusUnhandled = "unhandled"
	StatusHandled   = "handled"
	StatusIgnored   = "ignored"
)

// 告警收敛门槛：第 2 报距上次 ≥5 分钟，第 3 报距上次 ≥30 分钟，之后静默。
// 数值与 errmon / userbalance 一致——三处推同一个钉钉群，节奏不统一会让
// 接收方无法形成稳定预期。
const (
	alertSecondGapSec = 300
	alertThirdGapSec  = 1800
	alertMaxSends     = 3
)

// 配置默认值。lat_config 各列为 0 表示未配置，读取侧回落到这里。
// 阈值默认 30s 是首字延迟的业务痛点线；占比默认 20% 而非更低，是因为
// 单发慢请求在任何模型上都常见，低占比会让告警变成噪声。
const (
	defaultThresholdMs = 30000
	defaultRatioPct    = 20
	defaultWindowSec   = 300
	defaultPollSec     = 60
	defaultMinSamples  = 5
)

// Config 是全局延迟预警配置。
type Config struct {
	ThresholdMs int64  `json:"threshold_ms"`
	RatioPct    int    `json:"ratio_pct"`
	WindowSec   int    `json:"window_sec"`
	PollSec     int    `json:"poll_sec"`
	MinSamples  int    `json:"min_samples"`
	UpdatedAt   int64  `json:"updated_at"`
	UpdatedBy   string `json:"updated_by"`
}

// DefaultConfig 返回全默认配置，空库与读库失败时使用。
func DefaultConfig() Config {
	return Config{
		ThresholdMs: defaultThresholdMs,
		RatioPct:    defaultRatioPct,
		WindowSec:   defaultWindowSec,
		PollSec:     defaultPollSec,
		MinSamples:  defaultMinSamples,
	}
}

// withDefaults 把零值列回落成默认值。存量库漏列或页面只改了部分字段时，
// 零值不能直接生效——threshold_ms=0 会让每条日志都算命中。
func (c Config) withDefaults() Config {
	d := DefaultConfig()
	if c.ThresholdMs <= 0 {
		c.ThresholdMs = d.ThresholdMs
	}
	if c.RatioPct <= 0 || c.RatioPct > 100 {
		c.RatioPct = d.RatioPct
	}
	if c.WindowSec <= 0 {
		c.WindowSec = d.WindowSec
	}
	if c.PollSec <= 0 {
		c.PollSec = d.PollSec
	}
	if c.MinSamples <= 0 {
		c.MinSamples = d.MinSamples
	}
	return c
}

// ValidateConfig 校验页面提交的配置。返回 nil 表示可保存。
// 上限不是技术限制而是防误输：阈值 24 小时、窗口 1 天、周期 1 小时、
// 样本数 1 万，超出这些值的配置几乎必然是多打了几个零。
func ValidateConfig(c Config) error {
	if c.ThresholdMs <= 0 || c.ThresholdMs > 86400000 {
		return fmt.Errorf("延迟阈值需在 1..86400000 毫秒之间")
	}
	if c.RatioPct <= 0 || c.RatioPct > 100 {
		return fmt.Errorf("命中占比需在 1..100 之间")
	}
	if c.WindowSec < 60 || c.WindowSec > 86400 {
		return fmt.Errorf("判定窗口需在 60..86400 秒之间")
	}
	if c.PollSec < 10 || c.PollSec > 3600 {
		return fmt.Errorf("轮询周期需在 10..3600 秒之间")
	}
	if c.MinSamples < 1 || c.MinSamples > 10000 {
		return fmt.Errorf("最小样本数需在 1..10000 之间")
	}
	return nil
}

// AlertState 是单个事件的告警收敛状态：已发次数、时间与人工确认位。
type AlertState struct {
	EventID   int64 `json:"event_id"`
	FirstAt   int64 `json:"first_at"`
	LastAt    int64 `json:"last_at"`
	SentCount int   `json:"sent_count"`
	Acked     bool  `json:"acked"`
}

// NextSend 决定本次是否放行发送，返回 (放行, 序号 1..3)。
// 规则与 errmon.NextSend 一致：未见过 → 首报；已人工确认或满 3 报 → 静默；
// 未到间隔门槛 → 静默。第 2 报门槛 5 分钟，第 3 报门槛 30 分钟。
func NextSend(st AlertState, found bool, now int64) (bool, int) {
	if !found {
		return true, 1
	}
	if st.Acked || st.SentCount >= alertMaxSends {
		return false, 0
	}
	gap := int64(alertSecondGapSec)
	if st.SentCount == 2 {
		gap = alertThirdGapSec
	}
	if now-st.LastAt < gap {
		return false, 0
	}
	return true, st.SentCount + 1
}

// Sample 是一条命中样本（延迟 ≥ 阈值的调用）的本地副本。
type Sample struct {
	ID          int64  `json:"id"`
	StationID   string `json:"station_id"`
	SrcLogID    int64  `json:"src_log_id"`
	CreatedAt   int64  `json:"created_at"`
	IngestedAt  int64  `json:"ingested_at"`
	Username    string `json:"username"`
	TokenID     int64  `json:"token_id"`
	TokenName   string `json:"token_name"`
	ModelName   string `json:"model_name"`
	ChannelID   int64  `json:"channel_id"`
	ChannelName string `json:"channel_name"`
	RequestID   string `json:"request_id"`
	LatencyMs   int64  `json:"latency_ms"`
	IsStream    bool   `json:"is_stream"`
	Group       string `json:"group"`
	EventID     int64  `json:"event_id"`
}

// Event 是合并后的延迟事件。去重类统计由查询侧实时聚合填充，不落库。
type Event struct {
	ID           int64  `json:"id"`
	MergeKey     string `json:"merge_key"`
	StationID    string `json:"station_id"`
	ChannelID    int64  `json:"channel_id"`
	ChannelName  string `json:"channel_name"`
	ModelName    string `json:"model_name"`
	ThresholdMs  int64  `json:"threshold_ms"`
	RatioPct     int    `json:"ratio_pct"`
	SampleTotal  int64  `json:"sample_total"`
	SampleHit    int64  `json:"sample_hit"`
	MaxLatencyMs int64  `json:"max_latency_ms"`
	HitCount     int64  `json:"hit_count"`
	StreamHits   int64  `json:"stream_hits"`
	NonStreamHit int64  `json:"nonstream_hits"`
	FirstSeen    int64  `json:"first_seen"`
	LastSeen     int64  `json:"last_seen"`
	Status       string `json:"status"`
	Resolution   string `json:"resolution"`
	HandledBy    string `json:"handled_by"`
	HandledAt    int64  `json:"handled_at"`
	CreatedAt    int64  `json:"created_at"`

	// TokenCount 是该事件涉及的去重令牌数（COUNT DISTINCT over lat_sample）。
	// 用令牌而非用户衡量影响面：一个用户名下多个令牌常分属不同业务，
	// 令牌粒度才对得上实际调用方。
	TokenCount int64 `json:"token_count"`
	// AvgLatencyMs 是该事件所有命中样本的平均延迟，用于区分
	//「刚过 30s 线」与「动辄 120s」——两者紧急程度不同。
	AvgLatencyMs int64 `json:"avg_latency_ms"`
}

// mergeKeyOf 计算合并键：{station}|{channel_id}|{model}。
//
// 不含状态码分量（延迟事件无错误码），也不含用户/令牌分量：延迟慢是渠道侧
// 或模型侧的问题，按用户拆会把同一个慢渠道炸成人均一条，反而看不出面。
// 用户维度由详情页的「影响 N 个用户」表达。
func mergeKeyOf(stationID string, channelID int64, model string) string {
	return fmt.Sprintf("%s|%d|%s", stationID, channelID, model)
}

// latencyOf 从一条主站消费日志算出归一化延迟（毫秒），第二个返回值为
// false 表示该条不是有效延迟观测值，不得计入分母也不得计入命中。
//
// 分两种口径：
//   - 流式（is_stream=true）：取 Other.frt，即首字延迟，单位已是毫秒。
//     frt <= 0 是上游标记「断流未测到首字」的哨兵值（实际写 -1000），
//     不是真实观测值，计入会污染占比，故剔除。Other 缺 frt 键同样剔除。
//   - 非流式：无首字概念，取 use_time（秒）换算毫秒。use_time <= 0
//     说明上游未记录耗时，剔除。
func latencyOf(r upstream.LogRow) (int64, bool) {
	if r.IsStream {
		frt, ok := frtFromOther(r.Other)
		if !ok || frt <= 0 {
			return 0, false
		}
		return int64(frt), true
	}
	if r.UseTime <= 0 {
		return 0, false
	}
	return r.UseTime * 1000, true
}

// frtFromOther 从主站 logs.other 的 JSON 文本里取 frt（毫秒）。
// 键名与写入侧一致（service/log_info_generate.go 写 other["frt"]）。
// 空串、非法 JSON、缺键、类型不符均返回 ok=false。
func frtFromOther(otherJSON string) (float64, bool) {
	if otherJSON == "" || otherJSON == "{}" {
		return 0, false
	}
	var m struct {
		Frt *float64 `json:"frt"`
	}
	if err := json.Unmarshal([]byte(otherJSON), &m); err != nil {
		return 0, false
	}
	if m.Frt == nil {
		return 0, false
	}
	return *m.Frt, true
}

// GroupStat 是一个【站点+渠道+模型】组合在窗口内的判定统计。
type GroupStat struct {
	StationID   string
	ChannelID   int64
	ChannelName string
	ModelName   string
	Total       int64    // 窗口内有效样本总数（分母）
	Hit         int64    // 其中延迟 ≥ 阈值的条数（分子）
	StreamHit   int64    // 命中里的流式条数
	Samples     []Sample // 命中样本，落库用
}

// NonStreamHit 返回命中里的非流式条数。
func (g GroupStat) NonStreamHit() int64 { return g.Hit - g.StreamHit }

// RatioPct 返回命中占比的整数百分比（向下取整）。Total 为 0 时返回 0。
func (g GroupStat) RatioPct() int {
	if g.Total <= 0 {
		return 0
	}
	return int(g.Hit * 100 / g.Total)
}

// Breached 判定该组合是否越线。两道闸门都要过：
//
//  1. Total >= minSamples：样本太少不判定。窗口里只有 1 次调用且刚好超阈值，
//     占比就是 100%，据此报警是纯噪声。
//  2. RatioPct() > ratioPct：严格大于而非大于等于。配 20% 的人期望的是
//     「超过两成」，刚好两成不该触发。
func (g GroupStat) Breached(minSamples, ratioPct int) bool {
	if g.Total < int64(minSamples) {
		return false
	}
	return g.RatioPct() > ratioPct
}
