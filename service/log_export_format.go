package service

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"

	"github.com/QuantumNous/new-api/model"
)

// LogExportOther 用于解析 other JSON 中导出需要的字段
type LogExportOther struct {
	ModelRatio          float64           `json:"model_ratio"`
	CompletionRatio     float64           `json:"completion_ratio"`
	GroupRatio          float64           `json:"group_ratio"`
	UserGroupRatio      float64           `json:"user_group_ratio"`
	CacheTokens         int               `json:"cache_tokens"`
	CacheRatio          float64           `json:"cache_ratio"`
	CacheCreationTokens int               `json:"cache_creation_tokens"`
	CacheCreationRatio  float64           `json:"cache_creation_ratio"`
	ModelPrice          float64           `json:"model_price"`
	UpstreamModelName   string            `json:"upstream_model_name"`
	Frt                 float64           `json:"frt"`
	Claude              bool              `json:"claude"`
	UsageSemantic       string            `json:"usage_semantic"`
	BillingSource       string            `json:"billing_source,omitempty"`
	TaskID              string            `json:"task_id,omitempty"`
	BillingMode         string            `json:"billing_mode,omitempty"`
	CacheWriteTokens    int               `json:"cache_write_tokens,omitempty"`
	CacheCreation5m     int               `json:"cache_creation_tokens_5m,omitempty"`
	CacheCreation1h     int               `json:"cache_creation_tokens_1h,omitempty"`
	CacheCreation12h    int               `json:"cache_creation_tokens_12h,omitempty"`
	Image               bool              `json:"image,omitempty"`
	Audio               bool              `json:"audio,omitempty"`
	AudioSeparatePrice  bool              `json:"audio_input_seperate_price,omitempty"`
	ToolSurcharges      []json.RawMessage `json:"tool_surcharges,omitempty"`
}

func logTypeToString(t int) string {
	switch t {
	case 1:
		return "充值"
	case 2:
		return "消费"
	case 3:
		return "管理"
	case 4:
		return "系统"
	case 5:
		return "错误"
	case 6:
		return "退款"
	default:
		return "未知"
	}
}

// LogExportGroupRatio 返回导出「专属倍率」列的文本，与前端 getGroupRatioText 对齐：
// 优先展示用户分组专属倍率（user_group_ratio），未命中专属时写入侧存哨兵值 -1，
// 此时回退到普通分组倍率（group_ratio）。缺少该 fallback 会导致修改用户分组/标签、
// 使请求走普通分组倍率后，导出该列为空（页面因有同样 fallback 仍能回显）。
func LogExportGroupRatio(other LogExportOther) string {
	if other.UserGroupRatio > 0 {
		return fmt.Sprintf("%.2f", other.UserGroupRatio)
	}
	if other.GroupRatio > 0 {
		return fmt.Sprintf("%.2f", other.GroupRatio)
	}
	return ""
}

// LogExportChannel 返回导出「渠道」列的文本，形如 `渠道名(12)`。
// 渠道名由 model.GetAllLogsForExport 回填（渠道已删除时取不到，退化为纯 ID）；
// channel_id 为 0 的充值/管理/系统日志没有渠道，留空。
// 这里只反映真正计费的那个渠道，重试链路（other.admin_info.use_channel）不展开。
func LogExportChannel(log *model.Log) string {
	if log.ChannelId == 0 {
		return ""
	}
	if log.ChannelName == "" {
		return strconv.Itoa(log.ChannelId)
	}
	return fmt.Sprintf("%s(%d)", log.ChannelName, log.ChannelId)
}

// logExportHeader 是使用日志 CSV 的表头，与 buildLogExportRow 的返回值
// 严格一一对应。两者必须同步修改。
var logExportHeader = []string{
	"时间", "渠道", "用户名", "令牌名称", "分组", "类型",
	"请求模型", "实际模型",
	"输入tokens", "输出tokens", "缓存tokens", "缓存创建tokens",
	"总花费", "输入花费", "输出花费", "缓存读取花费", "缓存创建花费",
	"原价金额",
	"专属倍率",
	"用时(s)", "首字时间(s)", "流式",
	"IP", "请求ID",
}

func LogExportHeader() []string { return slices.Clone(logExportHeader) }

// LogExportRow 保持使用日志导出字段的既有顺序和分项计算。
func LogExportRow(log *model.Log, other LogExportOther, timeStr, totalCost string, displayUSD func(float64) string) []string {
	// 流式
	streamStr := "否"
	if log.IsStream {
		streamStr = "是"
	}

	// 缓存 tokens
	cacheTokensStr := strconv.Itoa(other.CacheTokens)
	cacheCreationTokens := max(other.CacheCreationTokens, other.CacheWriteTokens, other.CacheCreation5m+other.CacheCreation1h+other.CacheCreation12h)
	cacheCreationTokensStr := strconv.Itoa(cacheCreationTokens)

	// 四列花费明细
	inputCost := ""
	outputCost := ""
	cacheReadCost := ""
	cacheCreateCost := ""
	// 原价金额：与四列分项花费同源，唯一差别是不乘 groupRatio。
	// 仅倍率计费可分解出分项，按次计费与分层计费保持留空。
	originalCost := ""

	// model_price == -1 表示走倍率计费，此时才能计算分项花费
	// The legacy four-column formula cannot represent tiered expressions,
	// distinct cache-write TTL prices, separately priced media, or tool fees.
	// Keep the settled total but leave unsupported derived amounts blank.
	if other.ModelPrice < 0 && other.ModelRatio > 0 && other.BillingMode == "" &&
		other.CacheCreation5m == 0 && other.CacheCreation1h == 0 && other.CacheCreation12h == 0 &&
		!other.Image && !other.Audio && !other.AudioSeparatePrice && len(other.ToolSurcharges) == 0 {
		// 确定生效的 group_ratio
		groupRatio := other.GroupRatio
		if other.UserGroupRatio > 0 {
			groupRatio = other.UserGroupRatio
		}

		basePrice := other.ModelRatio * 2.0 // USD per 1M tokens

		// 输入花费：Claude API 的 prompt_tokens 已不包含缓存 tokens，无需减去
		inputTokens := log.PromptTokens
		isClaudeSemantic := other.Claude || other.UsageSemantic == "anthropic"
		if !isClaudeSemantic {
			inputTokens -= other.CacheTokens
			inputTokens -= cacheCreationTokens
		}
		if inputTokens < 0 {
			inputTokens = 0
		}
		inputUSD := float64(inputTokens) / 1_000_000 * basePrice * groupRatio
		inputCost = displayUSD(inputUSD)

		// 输出花费
		outputUSD := float64(log.CompletionTokens) / 1_000_000 * basePrice * other.CompletionRatio * groupRatio
		outputCost = displayUSD(outputUSD)

		// 缓存读取花费
		if other.CacheTokens > 0 && other.CacheRatio > 0 {
			cacheReadUSD := float64(other.CacheTokens) / 1_000_000 * basePrice * other.CacheRatio * groupRatio
			cacheReadCost = displayUSD(cacheReadUSD)
		}

		// 缓存创建花费
		if cacheCreationTokens > 0 && other.CacheCreationRatio > 0 {
			cacheCreateUSD := float64(cacheCreationTokens) / 1_000_000 * basePrice * other.CacheCreationRatio * groupRatio
			cacheCreateCost = displayUSD(cacheCreateUSD)
		}

		// 原价金额：上面四项去掉 groupRatio 后重新累加。页面计费公式把倍率
		// 作为整体乘数附在末尾，去掉它即为倍率前原价。刻意不用「总花费 /
		// 倍率」反推——免费分组 groupRatio 可能为 0，除法非法。
		// inputTokens 必须复用上面的变量，重新推导会在 Claude 语义判断上分叉。
		originalUSD := float64(inputTokens) / 1_000_000 * basePrice
		originalUSD += float64(log.CompletionTokens) / 1_000_000 * basePrice * other.CompletionRatio
		if other.CacheTokens > 0 && other.CacheRatio > 0 {
			originalUSD += float64(other.CacheTokens) / 1_000_000 * basePrice * other.CacheRatio
		}
		if cacheCreationTokens > 0 && other.CacheCreationRatio > 0 {
			originalUSD += float64(cacheCreationTokens) / 1_000_000 * basePrice * other.CacheCreationRatio
		}
		originalCost = displayUSD(originalUSD)
	}

	// 专属倍率：优先专属，未命中回退普通分组倍率（与前端回显一致）
	userGroupRatioStr := LogExportGroupRatio(other)

	// 首字时间（毫秒→秒）
	frtStr := ""
	if other.Frt > 0 {
		frtStr = fmt.Sprintf("%.2f", other.Frt/1000)
	}

	return []string{
		timeStr,
		LogExportChannel(log),
		log.Username,
		log.TokenName,
		log.Group,
		logTypeToString(log.Type),
		log.ModelName,
		// 实际模型：为空表示未发生模型映射。不回退填 log.ModelName，
		// 否则「无映射」与「映射到同名模型」在 CSV 里无法区分（页面同样
		// 只在 upstream_model_name 非空时才渲染实际模型标签）。
		other.UpstreamModelName,
		strconv.Itoa(log.PromptTokens),
		strconv.Itoa(log.CompletionTokens),
		cacheTokensStr,
		cacheCreationTokensStr,
		totalCost,
		inputCost,
		outputCost,
		cacheReadCost,
		cacheCreateCost,
		originalCost,
		userGroupRatioStr,
		strconv.Itoa(log.UseTime),
		frtStr,
		streamStr,
		log.Ip,
		log.RequestId,
	}
}
