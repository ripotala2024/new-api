package userbalance

import (
	"errors"
	"time"
)

// errInvalidID 是路由 {id} 非正整数时的固定错误。
var errInvalidID = errors.New("id 非法，须为正整数")

// nowSec 取当前秒级 unix，供 handler 侧试算过期态。
func nowSec() int64 { return time.Now().Unix() }

// itemView 是看板一行：对象快照 + 名单/阈值/判定叠加。
type itemView struct {
	ObjectView
	WatchID            int64 `json:"watch_id"`
	WatchEnabled       bool  `json:"watch_enabled"`
	OverrideThreshold  int64 `json:"override_threshold"`   // 0 表示未覆盖，用站点默认
	OverrideExpiryDays int   `json:"override_expiry_days"` // 0 表示未覆盖，用站点默认
	// EffectiveThreshold/EffectiveExpiryDays 是最终生效值（覆盖优先，否则站点默认），quota 单位。
	EffectiveThreshold  int64  `json:"effective_threshold"`
	EffectiveExpiryDays int    `json:"effective_expiry_days"`
	State               string `json:"state"`        // ok | below
	ExpiryState         string `json:"expiry_state"` // ok | soon | expired
	LastCheckedAt       int64  `json:"last_checked_at"`
	// 展示口径：按所属站点 CurrencyConfig 换算的金额文本（与业务站一致），前端直接渲染。
	// CurrencySymbol 空表示 TOKENS 模式（BalanceDisplay 为整数 quota 带千分位）。
	BalanceDisplay   string `json:"balance_display"`
	UsedDisplay      string `json:"used_display"`
	ThresholdDisplay string `json:"threshold_display"` // 生效阈值的显示金额；未设为空
	CurrencySymbol   string `json:"currency_symbol"`
	// OverrideThresholdInput 是覆盖阈值换算成显示货币的纯数值（未覆盖为 0），
	// 供前端填进「监控设置」表单的 number 输入框（带符号的文本无法填 number input）。
	OverrideThresholdInput float64 `json:"override_threshold_input"`
	// AlertSentCount/AlertAcked 是收敛摘要：已发第几报、是否已人工静默。
	AlertSentCount int  `json:"alert_sent_count"`
	AlertAcked     bool `json:"alert_acked"`
}

// alerting 表示该行当前处于任一告警态（余额不足或临期/已过期），用于置顶排序与 only_below 过滤。
func (it itemView) alerting() bool {
	return it.State == stateBelow || it.ExpiryState == expirySoon || it.ExpiryState == expiryExpired
}

// overviewResp 是看板响应。Errors 承载局部失败的站点，前端据此提示降级而非整页报错。
type overviewResp struct {
	Items    []itemView       `json:"items"`
	Stations []stationSummary `json:"stations"`
	Errors   []stationFailure `json:"errors"`
	Total    int              `json:"total"`
}

// stationSummary 是单站汇总卡数据。CurrencySymbol/QuotaPerUnit 供前端在阈值配置弹窗里
// 提示用户「按什么货币填」，并与后端换算口径保持一致。
type stationSummary struct {
	StationID      string `json:"station_id"`
	StationName    string `json:"station_name"`
	UserCount      int    `json:"user_count"`
	TokenCount     int    `json:"token_count"`
	BelowCount     int    `json:"below_count"`
	ExpiringCount  int    `json:"expiring_count"`
	CurrencySymbol string `json:"currency_symbol"` // 空=TOKENS 模式
	DisplayType    string `json:"display_type"`    // USD|CNY|TOKENS|CUSTOM
	Truncated      bool   `json:"truncated"`       // true 表示该站对象数超分页上限，数据不完整
}

// stationFailure 是单站采集失败信息。
type stationFailure struct {
	StationID   string `json:"station_id"`
	StationName string `json:"station_name"`
	Error       string `json:"error"`
}

// stationConfigView 是站点阈值配置的读回视图。阈值以 quota 存储，同时给出按显示货币
// 换算的数值与符号，让前端表单直接用用户熟悉的口径回显（与业务站看到的一致）。
type stationConfigView struct {
	StationID          string  `json:"station_id"`
	StationName        string  `json:"station_name"`
	UserThreshold      int64   `json:"user_threshold"`       // quota
	TokenThreshold     int64   `json:"token_threshold"`      // quota
	UserThresholdDisp  float64 `json:"user_threshold_disp"`  // 显示货币数值
	TokenThresholdDisp float64 `json:"token_threshold_disp"` // 显示货币数值
	CurrencySymbol     string  `json:"currency_symbol"`      // 空=TOKENS
	DisplayType        string  `json:"display_type"`
	ExpiryDays         int     `json:"expiry_days"`
	UpdatedAt          int64   `json:"updated_at"`
}

// watchView 是名单条目 + 最近一次判定结果。Balance/Threshold 以 quota 存，
// *Display 是按站点显示口径换算的金额文本，供前端直接渲染。
type watchView struct {
	Watch
	State            string `json:"state"`
	ExpiryState      string `json:"expiry_state"`
	Balance          int64  `json:"balance"`
	BalanceDisplay   string `json:"balance_display"`
	ThresholdDisplay string `json:"threshold_display"` // 覆盖阈值的显示金额；未覆盖为空
	CurrencySymbol   string `json:"currency_symbol"`
	LastCheckedAt    int64  `json:"last_checked_at"`
	AlertSentCount   int    `json:"alert_sent_count"`
	AlertAcked       bool   `json:"alert_acked"`
}
