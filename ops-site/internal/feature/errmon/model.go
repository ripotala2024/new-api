package errmon

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// 事件处置状态。对外只有「未处理 / 已处理 / 不需要处理」三态，
// 后两者都不再接收新日志，差别只在语义与必填说明。
const (
	StatusUnhandled = "unhandled"
	StatusHandled   = "handled"
	StatusIgnored   = "ignored"
)

// 收敛策略：每个事件默认只发一次，与 userbalance / latmon / datasource 一致——
// 四处推同一个钉钉群，节奏不统一会让接收方无法形成稳定预期。
// 例外是「再次告警」（Config.RealertEnabled）：未处置事件持续合并新报错时，
// 首报之后的批量复发不能被首报的静默态吞掉。

// AlertState 是单个事件的告警收敛状态：已发次数、时间、人工确认位与日志水位。
type AlertState struct {
	EventID   int64 `json:"event_id"`
	FirstAt   int64 `json:"first_at"`
	LastAt    int64 `json:"last_at"`
	SentCount int   `json:"sent_count"`
	Acked     bool  `json:"acked"`
	// LastLogID 是上次推送时事件已归入的最大 error_log.id，「新报错」从它之后开始计。
	LastLogID int64 `json:"last_log_id"`
}

// NextSend 决定本次是否放行发送，返回 (放行, 序号)。
//
//   - 未见过 → 首报放行，序号 1；
//   - 已人工确认或再次告警关闭 → 静默；
//   - 水位之后、窗口之内的新报错 newLogs 达到阈值 → 再次放行，序号递增。
//
// 事件处置或改回未处理时记录被删（见 Store.HandleEvent / ReopenEvent），
// 再次触发即视为新一轮首报。
func NextSend(st AlertState, found bool, newLogs int64, cfg Config) (bool, int) {
	if !found {
		return true, 1
	}
	if st.Acked || !cfg.RealertEnabled() {
		return false, 0
	}
	if newLogs < int64(cfg.RealertMinLogs) {
		return false, 0
	}
	return true, st.SentCount + 1
}

// ErrorLog 是一条业务站报错日志的本地副本。
type ErrorLog struct {
	ID                int64  `json:"id"`
	StationID         string `json:"station_id"`
	SrcLogID          int64  `json:"src_log_id"`
	CreatedAt         int64  `json:"created_at"`
	IngestedAt        int64  `json:"ingested_at"`
	Username          string `json:"username"`
	TokenID           int64  `json:"token_id"`
	TokenName         string `json:"token_name"`
	IP                string `json:"ip"`
	ModelName         string `json:"model_name"`
	ChannelID         int64  `json:"channel_id"`
	ChannelName       string `json:"channel_name"`
	RequestID         string `json:"request_id"`
	UpstreamRequestID string `json:"upstream_request_id"`
	StatusCode        int    `json:"status_code"`
	Content           string `json:"content"`
	Other             string `json:"other"`
	EventID           int64  `json:"event_id"`

	// 以下字段供日志详情弹窗复用日志归集的渲染逻辑。存量日志采集时无这些列，
	// 故为零值；前端按「0/空即不展示」处理，不会印出误导性的 0 元、0ms。
	LogType          int    `json:"type"`
	Quota            int64  `json:"quota"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	UseTime          int64  `json:"use_time"`
	IsStream         bool   `json:"is_stream"`
	Group            string `json:"group"`
}

// Event 是合并后的报错事件。去重类统计由查询侧实时聚合填充，不落库。
type Event struct {
	ID           int64  `json:"id"`
	MergeKey     string `json:"merge_key"`
	StationID    string `json:"station_id"`
	StatusCode   int    `json:"status_code"`
	ChannelID    int64  `json:"channel_id"`
	ChannelName  string `json:"channel_name"`
	ModelName    string `json:"model_name"`
	Username     string `json:"username"`
	TokenName    string `json:"token_name"`
	FirstContent string `json:"first_content"`
	FirstSeen    int64  `json:"first_seen"`
	LastSeen     int64  `json:"last_seen"`
	LogCount     int64  `json:"log_count"`
	Status       string `json:"status"`
	Resolution   string `json:"resolution"`
	HandledBy    string `json:"handled_by"`
	HandledAt    int64  `json:"handled_at"`
	CreatedAt    int64  `json:"created_at"`

	// 首条日志的请求 ID。事件下有 N 条日志即 N 个 request_id，列表只展示首条，
	// 需要按任意一条请求 ID 定位事件时走 EventFilter.RequestID 反查 error_log。
	FirstRequestID         string `json:"first_request_id"`
	FirstUpstreamRequestID string `json:"first_upstream_request_id"`

	// 以下为查询时实时聚合的去重统计（COUNT DISTINCT over error_log）。
	UserCount  int64 `json:"user_count"`
	TokenCount int64 `json:"token_count"`
	IPCount    int64 `json:"ip_count"`
	CallCount  int64 `json:"call_count"` // 去重 request_id 数 = 影响调用次数
}

// shouldIgnoreStatusCode 判断状态码是否无需监控（401/403 多为调用方鉴权或权限
// 问题而非渠道或系统故障），不创建事件也不推送告警。
func shouldIgnoreStatusCode(code int) bool {
	return code == http.StatusUnauthorized || code == http.StatusForbidden
}

// mergeKeyOf 计算一条日志的合并键：
// {station}|{channel_id}|{model}|{status}|{errSig}。
//
// 单一合并维度，不按用户分档——事件本身已经通过详情页的「影响 N 个用户」
// 与列表上的触发用户/令牌把用户维度表达清楚，再切一个「用户侧档」只会把
// 同一渠道同一模型的故障拆成人均一条，反而看不出面。
//
// errSig 是报错文案的归一化特征。只取 status_code 是不够的：实测同一个
// 500 里混着 upstream error: do request failed（上游挂了）和 field messages
// is required（调用方参数错），处置动作完全不同，合成一条会让人按错方向查。
// 归一化而非取 content 原值：原文末尾嵌着 request id，逐字比对会把同一个
// 「该令牌无权访问模型」炸成 20 条单日志事件，比不拆更难看。
func mergeKeyOf(lg ErrorLog) string {
	return fmt.Sprintf("%s|%d|%s|%d|%s",
		lg.StationID, lg.ChannelID, lg.ModelName, lg.StatusCode, errSignature(lg.Content))
}

// parseStatusFromOther 从上游 logs.other 的 JSON 文本里解析 status_code。
// 上游未把 status_code 提为独立列，只能从 other 取；缺列/空串/非法 JSON 均返回 0。
func parseStatusFromOther(otherJSON string) int {
	if otherJSON == "" {
		return 0
	}
	var m struct {
		StatusCode int `json:"status_code"`
	}
	if err := json.Unmarshal([]byte(otherJSON), &m); err != nil {
		return 0
	}
	return m.StatusCode
}
