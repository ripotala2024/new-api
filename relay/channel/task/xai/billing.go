package xai

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
)

// ticksPerUSD —— xAI usage.cost_in_usd_ticks 的换算率。
//
// 可信度 [低]：取自第三方实测标注（500000000 ticks = $0.50、400000000 = $0.40，两处自洽），
// 官方文档本机不可达未能直接核对。须经真实请求与 xAI console 计费对照校准；
// 若不符，改为让 AdjustBillingOnComplete 返回 0（退回纯按分辨率预扣估算）。
const ticksPerUSD = 1_000_000_000

// defaultEstimateSeconds 是请求未指定时长时的预扣估算秒数。
// 第三方称服务端默认 6 秒，可信度 [低]，待真实请求实测校正。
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
		resolution720p: 1.4, // $0.07 / $0.05
	},
	"grok-imagine-video-1.5": {
		resolution480p:  1.0,
		resolution720p:  1.75,  // $0.14 / $0.08
		resolution1080p: 3.125, // $0.25 / $0.08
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

	if resolution == resolution1080p && (!supportsExclusiveFields(modelName) || hasReferenceImages) {
		return resolution720p
	}
	return resolution
}

// supportsExclusiveFields 判定是否为 1.5 版本。
//
// 1.5 独占 1080p、last_frame、keyframes、reference_audios 四项能力，
// 「是否 1.5」是个稳定的领域概念，分辨率降级与独占字段过滤共用这一个判定。
func supportsExclusiveFields(modelName string) bool {
	return strings.Contains(modelName, "1.5")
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
