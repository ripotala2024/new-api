package dto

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

type ChannelSettings struct {
	ForceFormat            bool                   `json:"force_format,omitempty"`
	ThinkingToContent      bool                   `json:"thinking_to_content,omitempty"`
	Proxy                  string                 `json:"proxy"`
	PassThroughBodyEnabled bool                   `json:"pass_through_body_enabled,omitempty"`
	SystemPrompt           string                 `json:"system_prompt,omitempty"`
	SystemPromptOverride   bool                   `json:"system_prompt_override,omitempty"`
	IntentIntercept        *IntentInterceptConfig  `json:"intent_intercept,omitempty"`
}

type VertexKeyType string

const (
	VertexKeyTypeJSON   VertexKeyType = "json"
	VertexKeyTypeAPIKey VertexKeyType = "api_key"
)

type AwsKeyType string

const (
	AwsKeyTypeAKSK   AwsKeyType = "ak_sk" // 默认
	AwsKeyTypeApiKey AwsKeyType = "api_key"
)

type ChannelOtherSettings struct {
	AzureResponsesVersion                 string        `json:"azure_responses_version,omitempty"`
	VertexKeyType                         VertexKeyType `json:"vertex_key_type,omitempty"` // "json" or "api_key"
	OpenRouterEnterprise                  *bool         `json:"openrouter_enterprise,omitempty"`
	ClaudeBetaQuery                       bool          `json:"claude_beta_query,omitempty"`         // Claude 渠道是否强制追加 ?beta=true
	AllowServiceTier                      bool          `json:"allow_service_tier,omitempty"`        // 是否允许 service_tier 透传（默认过滤以避免额外计费）
	AllowInferenceGeo                     bool          `json:"allow_inference_geo,omitempty"`       // 是否允许 inference_geo 透传（仅 Claude，默认过滤以满足数据驻留合规
	AllowSpeed                            bool          `json:"allow_speed,omitempty"`               // 是否允许 speed 透传（仅 Claude，默认过滤以避免意外切换推理速度模式）
	AllowSafetyIdentifier                 bool          `json:"allow_safety_identifier,omitempty"`   // 是否允许 safety_identifier 透传（默认过滤以保护用户隐私）
	DisableStore                          bool          `json:"disable_store,omitempty"`             // 是否禁用 store 透传（默认允许透传，禁用后可能导致 Codex 无法使用）
	AllowIncludeObfuscation               bool          `json:"allow_include_obfuscation,omitempty"` // 是否允许 stream_options.include_obfuscation 透传（默认过滤以避免关闭流混淆保护）
	AwsKeyType                            AwsKeyType    `json:"aws_key_type,omitempty"`
	UpstreamModelUpdateCheckEnabled       bool          `json:"upstream_model_update_check_enabled,omitempty"`        // 是否检测上游模型更新
	UpstreamModelUpdateAutoSyncEnabled    bool          `json:"upstream_model_update_auto_sync_enabled,omitempty"`    // 是否自动同步上游模型更新
	UpstreamModelUpdateLastCheckTime      int64         `json:"upstream_model_update_last_check_time,omitempty"`      // 上次检测时间
	UpstreamModelUpdateLastDetectedModels []string      `json:"upstream_model_update_last_detected_models,omitempty"` // 上次检测到的可加入模型
	UpstreamModelUpdateLastRemovedModels  []string      `json:"upstream_model_update_last_removed_models,omitempty"`  // 上次检测到的可删除模型
	UpstreamModelUpdateIgnoredModels      []string      `json:"upstream_model_update_ignored_models,omitempty"`       // 手动忽略的模型
}

func (s *ChannelOtherSettings) IsOpenRouterEnterprise() bool {
	if s == nil || s.OpenRouterEnterprise == nil {
		return false
	}
	return *s.OpenRouterEnterprise
}
