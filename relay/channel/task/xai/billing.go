package xai

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/gin-gonic/gin"
)

// ticksPerUSD —— xAI usage.cost_in_usd_ticks 的换算率。
//
// 已由真实请求实测确立（2026-11-03，经一个透传 xAI 原始 usage 的中转站）：
//
//	grok-imagine-video            1s 480p →  500000000 ticks → $0.05/s
//	grok-imagine-video            6s 480p → 3000000000 ticks → $0.05/s（严格线性）
//	grok-imagine-video            1s 720p →  700000000 ticks → $0.07/s（/480p = 1.4）
//	grok-imagine-video-1.5        1s 480p →  800000000 ticks → $0.08/s
//	grok-imagine-video-1.5-lite   1s 480p →  200000000 ticks → $0.02/s
//	grok-imagine-video-1.5-lite   1s 720p →  300000000 ticks → $0.03/s（/480p = 1.5）
//
// 全部按 1e10 折算后与官方头条价（480p $0.05 / $0.08，720p $0.07）吻合到分位。
//
// 图片输入额外计费：1s 480p 带 image 首帧为 520000000 ticks，即 +$0.002。
// 本实现不为图片数量单独建模 —— 按实际花费结算会自动覆盖这个维度。
//
// 注意不是 1e9：spec 引用的第三方标注「500000000 ticks = $0.50」把 480p 的
// 1 秒单价误当成 $0.50，按 1e9 结算会超收 10 倍。
const ticksPerUSD = 10_000_000_000

// defaultEstimateSeconds 是请求未指定时长时的预扣估算秒数。
//
// 实测 xAI 对 resolution 是必填（不传报 "resolution is required"），duration 未实测到
// 服务端默认值。保留 6 秒作为预扣估算的保守取值 —— 预扣偏差由 AdjustBillingOnComplete
// 按实际花费结算消除。
const defaultEstimateSeconds = 6

// resolutionRatios 分辨率倍率，相对各模型 480p 基准档。
//
// 可信度 [低-中]：picassoia 与 wavespeed 两个独立第三方交叉吻合；1.5 的 480p=$0.08
// 与官方头条价精确吻合，为分档表提供间接支撑。本实现不依赖这张表做最终结算 ——
// 它只用于预扣估算，误差由 AdjustBillingOnComplete 的差额结算消除。
//
// 表中刻意不含 ("grok-imagine-video", "1080p")：基础版不支持 1080p，降级发生在
// effectiveResolution，查倍率时传进来的已经是 720p。
var resolutionRatios = map[string]map[string]float64{
	"grok-imagine-video": {
		resolution480p: 1.0,
		resolution720p: 1.4, // $0.07 / $0.05 —— 已实测确认（7e8 / 5e8 ticks）
	},
	"grok-imagine-video-1.5": {
		resolution480p:  1.0,
		resolution720p:  1.75,  // $0.14 / $0.08
		resolution1080p: 3.125, // $0.25 / $0.08
	},
	"grok-imagine-video-1.5-lite": {
		resolution480p: 1.0,
		resolution720p: 1.5, // $0.03 / $0.02 —— 已实测确认（3e8 / 2e8 ticks）
	},
}

// ResolutionRatio 查某模型在给定分辨率下的倍率。
// 未知模型或未配置的档位回退 1.0（基准档），不做降级判定 —— 降级是 effectiveResolution 的职责。
func ResolutionRatio(modelName, resolution string) float64 {
	table, ok := resolutionRatios[modelName]
	if !ok {
		return 1.0
	}
	if ratio, ok := table[normalizeResolution(resolution)]; ok {
		return ratio
	}
	return 1.0
}

// effectiveResolution 是有效分辨率的唯一推导入口。
//
// 请求体构造与 EstimateBilling 两侧都必须调它，不得各自判断 ——
// 否则会出现「预扣按 1080p 的 3.125 倍而实际发出 720p」这类计费漂移。
//
// 两条降级规则：
//   - 基础版（非 1.5）官方最高 720p，请求 1080p 降级为 720p；
//   - R2V 模式（reference_images 非空）官方最高 720p。
func effectiveResolution(modelName, requested string, hasReferenceImages bool) string {
	resolution := normalizeResolution(requested)
	if resolution == "" {
		resolution = resolution480p
	}

	if resolution == resolution1080p && (!supports1080p(modelName) || hasReferenceImages) {
		return resolution720p
	}
	return resolution
}

// supports1080p 判定模型是否支持 1080p 输出。
//
// 云雾专用别名允许 1080p；其他模型只有 grok-imagine-video-1.5 支持：基础版最高 720p；1.5-lite 实测只有
// 480p/720p 两个价档，同样没有 1080p。
func supports1080p(modelName string) bool {
	if modelName == billing_setting.YunwuGrokLiteModel {
		return true
	}
	return supportsExclusiveFields(modelName) && !isLiteVariant(modelName)
}

// EstimateUsageFacts uses the transmitted payload, so truncated references and duration
// are billed once, and aliases/model mappings cannot change the pricing identity.
func (a *TaskAdaptor) EstimateUsageFacts(c *gin.Context, info *relaycommon.RelayInfo) map[string]any {
	if info.OriginModelName != billing_setting.YunwuGrokLiteModel {
		return nil
	}
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return nil
	}
	payload, err := a.convertToRequestPayload(&req, info)
	if err != nil {
		return nil
	}
	seconds := defaultEstimateSeconds
	if payload.Duration != nil {
		seconds = *payload.Duration
	}
	images := len(payload.ReferenceImages) + len(payload.Keyframes)
	if payload.Image != nil && payload.Image.URL != "" {
		images++
	}
	if payload.LastFrame != nil && payload.LastFrame.URL != "" {
		images++
	}
	return map[string]any{"seconds": float64(seconds), "resolution": payload.Resolution, "input_images": float64(images)}
}

// supportsExclusiveFields 判定是否为 1.5 系列。
//
// 1.5 系列独占 last_frame、keyframes、reference_audios 三项能力。
// 「是否 1.5」是个稳定的领域概念，独占字段过滤与分辨率上限判定共用这一个基础判定。
func supportsExclusiveFields(modelName string) bool {
	return strings.Contains(modelName, "1.5")
}

func isLiteVariant(modelName string) bool {
	return strings.HasSuffix(modelName, "-lite")
}

func normalizeResolution(resolution string) string {
	return strings.ToLower(strings.TrimSpace(resolution))
}

// EstimateBilling 返回预扣阶段的 OtherRatios：请求秒数 × 分辨率倍率。
//
// 返回 nil 表示不附加倍率。GetTaskRequest 失败时返回 nil 而不 panic ——
// 上游 PR #4217 的同名方法在图片输入时必崩。
func (a *TaskAdaptor) EstimateBilling(c *gin.Context, info *relaycommon.RelayInfo) map[string]float64 {
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return nil
	}

	seconds := defaultEstimateSeconds
	if d := ResolveDuration(&req); d != nil && *d > 0 {
		seconds = *d
	}

	var meta struct {
		Resolution string `json:"resolution"`
	}
	if req.Metadata != nil {
		if v, ok := req.Metadata["resolution"].(string); ok {
			meta.Resolution = v
		}
	}
	requested := meta.Resolution
	if requested == "" {
		requested = SizeToResolution(req.Size)
	}

	resolution := effectiveResolution(info.UpstreamModelName, requested, hasReferenceImages(&req))

	return map[string]float64{
		"seconds":    float64(seconds),
		"resolution": ResolutionRatio(info.UpstreamModelName, resolution),
	}
}

// AdjustBillingOnComplete 用上游回报的实际花费覆盖预扣额度。
//
// 优于按分辨率猜价：不依赖低可信度的第三方分档表做最终结算、自动跟随 xAI 调价、
// 自动正确处理「实际秒数 ≠ 请求秒数」、自动正确处理审核拦截时 xAI 仍收费的情况。
//
// 响应体从 task.Data 重新解析（轮询时落的是 redactVideoResponseBody(responseBody)）——
// TaskInfo 结构没有 cost 字段。
//
// 返回 0 表示保持预扣不变：拿不到实际花费时不乱改。
func (a *TaskAdaptor) AdjustBillingOnComplete(task *model.Task, taskResult *relaycommon.TaskInfo) int {
	if task == nil || task.PrivateData.BillingContext == nil {
		return 0
	}

	var resp videoStatusResponse
	if err := common.Unmarshal(task.Data, &resp); err != nil {
		return 0
	}
	if resp.Usage == nil || resp.Usage.CostInUsdTicks <= 0 {
		return 0
	}

	groupRatio := task.PrivateData.BillingContext.GroupRatio
	usd := float64(resp.Usage.CostInUsdTicks) / ticksPerUSD
	return int(usd * common.QuotaPerUnit * groupRatio)
}

// hasReferenceImages 判定是否为 R2V 模式。Task 9 引入 reference_images 字段后，
// 此处读的是客户端 metadata 中的同名键。
func hasReferenceImages(req *relaycommon.TaskSubmitReq) bool {
	if req == nil || req.Metadata == nil {
		return false
	}
	refs, ok := req.Metadata["reference_images"].([]any)
	return ok && len(refs) > 0
}
