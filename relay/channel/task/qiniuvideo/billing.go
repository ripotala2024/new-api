package qiniuvideo

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
)

// EstimateBilling 把「秒数 × 档位倍率」交给计费层。
//
// 渠道侧 ModelPrice 只需填无声档的每秒单价（$0.10），四档差异由 tier 倍率表达：
//
//	无声 SD = 1.0   有声 SD = 1.5   无声 4K = 3.0   有声 4K = 3.5
//
// 最终扣费 = ModelPrice × seconds × tier。
//
// 时长缺省时套 defaultDurationSeconds（8 秒），与上游实际出片时长一致 —— 实测不传
// duration 的请求返回 duration=8，若此处按 1 秒预扣会少收 8 倍。
func (a *TaskAdaptor) EstimateBilling(c *gin.Context, info *relaycommon.RelayInfo) map[string]float64 {
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return nil
	}
	if info == nil {
		return nil
	}

	// 必须用吸附后的档位，不能用客户端原值：上游只出 4/6/8 秒片并按档位计费，
	// 请求 5 秒实际出 6 秒，按 5 秒预扣就会系统性少收。
	seconds := snapDurationSeconds(resolveDuration(&req))

	tier := resolveTier(resolveGenerateAudio(&req), resolveResolution(&req))

	// 用 UpstreamModelName 而非 OriginModelName：倍率表的键是上游短名
	// （veo3.1 / veo3.1-fast），客户端可能传模型广场的长名，经渠道映射后
	// 才与表对齐。传原始名会命中 fallback，标准档就会按 fast 倍率算。
	return map[string]float64{
		"seconds": float64(seconds),
		"tier":    tierRatio(info.UpstreamModelName, tier),
	}
}

// AdjustBillingOnComplete 用上游回报的真实时长重算最终扣费。
//
// 返回 0 表示沿用预扣值。上游结果体里带实际 duration，若与预扣所用秒数不同
// （例如把 1 秒请求按最小时长出片），按真实值重算，避免长期偏差累积。
//
// 档位倍率不重算：结果体只回报时长，不回报音频与分辨率，沿用提交时的判定。
func (a *TaskAdaptor) AdjustBillingOnComplete(task *model.Task, taskResult *relaycommon.TaskInfo) int {
	if task == nil || task.PrivateData.BillingContext == nil {
		return 0
	}

	var result resultResponse
	if err := common.Unmarshal(task.Data, &result); err != nil {
		return 0
	}
	if result.Video == nil || result.Video.Duration <= 0 {
		return 0
	}

	ctx := task.PrivateData.BillingContext
	ratios := ctx.OtherRatios
	if ratios == nil {
		return 0
	}

	estimatedSeconds, ok := ratios["seconds"]
	if !ok || estimatedSeconds <= 0 {
		return 0
	}

	actualSeconds := float64(result.Video.Duration)
	if actualSeconds == estimatedSeconds {
		return 0
	}

	// 按真实秒数与预扣秒数的比例缩放原始扣费，其余乘子（档位、分组、模型单价）
	// 全部保持不变，避免在此处重复推导计费公式。
	scaled := float64(task.Quota) * actualSeconds / estimatedSeconds
	if scaled <= 0 {
		return 0
	}
	return int(scaled)
}
