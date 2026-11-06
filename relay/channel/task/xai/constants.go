package xai

import "github.com/QuantumNous/new-api/setting/billing_setting"

// ModelList 前两个 ID 取自官方 xai_sdk/types/model.py 的 VideoGenerationModel Literal，
// 与 @ai-sdk/xai 的 index.d.ts 一致。
//
// grok-imagine-video-1.5-lite 由真实请求实测确认可用（2026-11-03）：提交被接受、
// 轮询到 done、响应回显的 model 字段逐字为该 ID（未被中转层改写），单价 $0.02/s @480p。
// 它不在官方 SDK 的 Literal 列表里 —— 该列表的发布时间早于这个模型。
var ModelList = []string{
	"grok-imagine-video",
	"grok-imagine-video-1.5",
	"grok-imagine-video-1.5-lite",
	billing_setting.YunwuGrokLiteModel,
}

var ChannelName = "xai-video"
