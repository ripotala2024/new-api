package xai

import "github.com/QuantumNous/new-api/common"

// mediaRef 是官方 image / last_frame / reference_images 共用的媒体引用结构。
// url 可为公网 URL 或 data:image/jpeg;base64,... 形式。
type mediaRef struct {
	URL string `json:"url,omitempty"`
}

// videoGenerationRequest 是 POST /v1/videos/generations 的上游请求体。
// 字段名取自官方 xai-sdk protobuf 与 @ai-sdk/xai 实际构造的 JSON，非推测。
//
// 可选标量用指针 + omitempty：客户端未传 → nil → 省略；显式传 0/false → 非 nil → 仍发往上游。
//
// 结构中刻意不含 seed / fps / n —— 官方对这三者主动抛警告（do not support seed /
// custom FPS / generating multiple videos per call）。也不含 storage_options，
// 该字段会在网关自己的 xAI 账号里产生存储计费，不接受客户端传入。
type videoGenerationRequest struct {
	Model           string     `json:"model"`
	Prompt          string     `json:"prompt"`
	Image           *mediaRef  `json:"image,omitempty"`
	Duration        *int       `json:"duration,omitempty"`
	Resolution      string     `json:"resolution,omitempty"`
	AspectRatio     string     `json:"aspect_ratio,omitempty"`
	GenerateAudio   *bool      `json:"generate_audio,omitempty"`
	ReferenceImages []mediaRef `json:"reference_images,omitempty"`
	User            string     `json:"user,omitempty"`

	// 以下三项仅 grok-imagine-video-1.5 支持，基础版请求中一律丢弃。
	LastFrame       *mediaRef  `json:"last_frame,omitempty"`
	Keyframes       []keyframe `json:"keyframes,omitempty"`
	ReferenceAudios []audioRef `json:"reference_audios,omitempty"`
}

// keyframe 钉死指定时间点的画面。官方约束：最多 4 个，0 < timestamp_s < duration。
type keyframe struct {
	Image      mediaRef `json:"image"`
	TimestampS float64  `json:"timestamp_s"`
}

// audioRef 引用预置音色。官方约束：最多 3 个。
type audioRef struct {
	VoiceID string `json:"voice_id"`
}

// submitResponse 是提交响应。官方 schema 只有这一个字段，缺失即报错。
type submitResponse struct {
	RequestID string `json:"request_id"`
}

// extractErrorMessage 从 xAI 的三种错误体 union 形式中提取可读信息，提取不到返回空串。
//
//	{ "error": { "message": "...", "type": "...", "param": null, "code": "..." } }
//	{ "code": "...", "error": "..." }
//	{ "error": "speed must be between 0.7 and 1.5" }
//
// 刻意解成 map[string]any 而不声明错误 DTO：code 可能是 string 也可能是 number，
// 声明为具体类型会让数字 code 导致整体解析失败、连 message 都提取不到。
// code 本身不参与消息提取，所以不需要为它定类型 —— 这正是绕开 union 的办法。
func extractErrorMessage(respBody []byte) string {
	var body map[string]any
	if err := common.Unmarshal(respBody, &body); err != nil {
		return ""
	}

	switch errField := body["error"].(type) {
	case string:
		return errField
	case map[string]any:
		if msg, ok := errField["message"].(string); ok {
			return msg
		}
	}
	return ""
}

// videoStatusResponse 是 GET /v1/videos/{request_id} 的轮询响应。
type videoStatusResponse struct {
	Status   string `json:"status"` // pending / done / failed / expired，可能缺失
	Progress int    `json:"progress"`
	Model    string `json:"model"`
	Video    *struct {
		URL      string `json:"url"`
		Duration int    `json:"duration"` // 实际生成秒数，结算以此为准
		// RespectModeration 用 *bool 以区分「上游未返回该字段」与「显式 false」——
		// 审核拦截的判定只在显式 false 时触发。
		RespectModeration *bool `json:"respect_moderation"`
	} `json:"video"`
	Usage *struct {
		CostInUsdTicks int64 `json:"cost_in_usd_ticks"`
	} `json:"usage"`
}
