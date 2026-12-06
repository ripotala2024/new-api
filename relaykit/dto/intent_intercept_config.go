package dto

// 本文件随上游 dto/ -> relaykit/dto 的整体搬迁而来（原在 dto/channel_settings.go）。
// ChannelSettings 已搬到本包，其 IntentIntercept 字段引用的类型也必须跟过来。
// 消费方：service/intent_routing.go（NormalizeIntentConfig / ValidateIntentRoutes）、
// service/intent_intercept.go（CheckIdentityIntent*）。

type IntentMatchType string

const (
	IntentMatchExact  IntentMatchType = "exact"
	IntentMatchPrefix IntentMatchType = "prefix"
	IntentMatchGlob   IntentMatchType = "glob"
	IntentMatchRegex  IntentMatchType = "regex"
)

// IntentRoute 单条意图拦截路由：按入参 model 匹配后转向 target_channel/target_model。
type IntentRoute struct {
	MatchType IntentMatchType `json:"match_type,omitempty"`
	// MatchType 为空仅在 IsDefault=true 时合法；否则需要 ValidateIntentRoutes 拒绝保存。
	Pattern         string `json:"pattern,omitempty"`
	TargetChannelId int    `json:"target_channel_id,omitempty"`
	TargetModel     string `json:"target_model,omitempty"`
	SystemPrompt    string `json:"system_prompt,omitempty"`
	IsDefault       bool   `json:"is_default,omitempty"`
}

// IntentInterceptConfig 渠道身份意图拦截配置：命中身份类问题后按 Routes 路由到目标渠道/模型。
type IntentInterceptConfig struct {
	Enabled            bool          `json:"enabled,omitempty"`
	UseBuiltinKeywords *bool         `json:"use_builtin_keywords,omitempty"` // nil 视为 true
	CustomKeywords     []string      `json:"custom_keywords,omitempty"`
	Routes             []IntentRoute `json:"routes,omitempty"`

	// legacy 字段，仅用于兼容反序列化；归一化后清空，序列化时 omitempty 自然消失。
	TargetChannelId int    `json:"target_channel_id,omitempty"`
	TargetModel     string `json:"target_model,omitempty"`
	SystemPrompt    string `json:"system_prompt,omitempty"`
}
