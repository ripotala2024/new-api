package qiniuvideo

import (
	"encoding/json"
	"strconv"
	"strings"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

// resolveDuration 解析客户端请求的出片秒数。
//
// 优先级：duration（整数）> seconds（字符串，OpenAI 风格）> metadata.duration。
// 全部缺失时返回 0，由调用方决定是否套用 defaultDurationSeconds。
func resolveDuration(req *relaycommon.TaskSubmitReq) int {
	if req == nil {
		return 0
	}
	if req.Duration > 0 {
		return req.Duration
	}
	if s := strings.TrimSpace(req.Seconds); s != "" {
		// seconds 可能是 "4" 或 "4.0"，两种都接受。
		if v, err := strconv.ParseFloat(s, 64); err == nil && v > 0 {
			return int(v)
		}
	}
	if req.Metadata != nil {
		if v, ok := req.Metadata["duration"]; ok {
			if d := toInt(v); d > 0 {
				return d
			}
		}
	}
	return 0
}

// snapDurationSeconds 把任意请求秒数吸附到上游唯一接受的 4/6/8 三档。
//
// 向上取整而非就近取整：上游只会出更长的片并按更长时长计费，向下取整会让
// 预扣低于实际成本。超过 8 秒封顶到 8，缺省（0）走 defaultDurationSeconds。
//
// 计费侧必须复用这个结果，否则预扣按客户端原值、上游按吸附后的档位出片，
// 两边时长不一致就会系统性少收或多收。
func snapDurationSeconds(seconds int) int {
	if seconds <= 0 {
		return defaultDurationSeconds
	}
	for _, tier := range supportedDurations {
		if seconds <= tier {
			return tier
		}
	}
	return supportedDurations[len(supportedDurations)-1]
}

// formatDuration 把秒数渲染成上游要求的带单位字符串，如 8 -> "8s"。
func formatDuration(seconds int) string {
	return strconv.Itoa(snapDurationSeconds(seconds)) + "s"
}

// splitModelVariant 把模型名拆成基础名与变体后缀。
//
// veo3.1-fast -> ("veo3.1", "fast")；veo3.1 -> ("veo3.1", "")。
func splitModelVariant(modelName string) (base string, variant string) {
	modelName = strings.TrimSpace(modelName)
	for _, suffix := range modelVariantSuffixes {
		if strings.HasSuffix(modelName, suffix) {
			return strings.TrimSuffix(modelName, suffix), strings.TrimPrefix(suffix, "-")
		}
	}
	return modelName, ""
}

// submitModelPath 返回提交用的路径片段，变体折成子路径（veo3.1/fast）。
func submitModelPath(modelName string) string {
	base, variant := splitModelVariant(modelName)
	if variant == "" {
		return base
	}
	return base + "/" + variant
}

// queryModelPath 返回任务查询用的路径片段，始终是基础模型名。
//
// 上游提交 veo3.1/fast 后，返回的 response_url 指向 veo3.1 而非 veo3.1/fast；
// 用提交路径去查会 404，因此这里必须剥掉变体后缀。
func queryModelPath(modelName string) string {
	base, _ := splitModelVariant(modelName)
	return base
}

// resolveGenerateAudio 解析是否需要音轨。
//
// 返回 nil 表示客户端未表态。调用方必须把 nil 当作「需要显式传 false」处理：
// 上游在参数缺失时默认生成音频并按有声档计费，静默跟随会让无声请求被多收 50%。
func resolveGenerateAudio(req *relaycommon.TaskSubmitReq) *bool {
	if req == nil || req.Metadata == nil {
		return nil
	}
	for _, key := range []string{"generate_audio", "generateAudio", "audio"} {
		v, ok := req.Metadata[key]
		if !ok {
			continue
		}
		if b, ok := toBool(v); ok {
			return &b
		}
	}
	return nil
}

// resolveResolution 解析目标分辨率标识，统一小写。
//
// 优先 metadata.resolution，其次由 size（如 "1280x720"）推导。
func resolveResolution(req *relaycommon.TaskSubmitReq) string {
	if req == nil {
		return ""
	}
	if req.Metadata != nil {
		for _, key := range []string{"resolution", "quality"} {
			if v, ok := req.Metadata[key].(string); ok {
				if s := strings.ToLower(strings.TrimSpace(v)); s != "" {
					return s
				}
			}
		}
	}
	return sizeToResolution(req.Size)
}

// sizeToResolution 把 "1920x1080" 形式的尺寸折算成分辨率档位标识。
func sizeToResolution(size string) string {
	s := strings.ToLower(strings.TrimSpace(size))
	if s == "" {
		return ""
	}
	parts := strings.SplitN(s, "x", 2)
	if len(parts) != 2 {
		return s
	}
	w, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return s
	}
	switch {
	case w >= resolution4KThreshold:
		return "4k"
	case w >= 1920:
		return "1080p"
	default:
		return "720p"
	}
}

// is4K 判定分辨率标识是否落在 4K 计费档。
func is4K(resolution string) bool {
	r := strings.ToLower(strings.TrimSpace(resolution))
	if r == "" {
		return false
	}
	if strings.Contains(r, "4k") || strings.Contains(r, "2160") {
		return true
	}
	// 形如 "3840x2160" 的原始尺寸也要覆盖。
	if strings.Contains(r, "x") {
		return sizeToResolution(r) == "4k"
	}
	return false
}

// resolveTier 把音频与分辨率两个维度映射成四档计费标识。
//
// audioEnabled 为 nil 时按「上游默认生成音频」处理，落到有声档，与
// buildRequestPayload 显式下传 false 的行为保持一致：两处必须同源，
// 否则会出现「按无声计费、按有声出片」的净亏。
func resolveTier(audioEnabled *bool, resolution string) string {
	audio := true
	if audioEnabled != nil {
		audio = *audioEnabled
	}
	fourK := is4K(resolution)
	switch {
	case audio && fourK:
		return tierAudio4K
	case !audio && fourK:
		return tierSilent4K
	case audio:
		return tierAudioSD
	default:
		return tierSilentSD
	}
}

// tierRatio 返回档位相对该模型基准档（无声 SD）的倍率。
//
// 以无声 SD 为 1，渠道侧的 ModelPrice 直接填「每秒无声单价」即可在后台调价，
// 其余三档由本倍率推导，配置项只需维护一个数字。
//
// 必须传模型名：fast 与标准档的倍率结构不同（有声 1.5 对 2.0，4K 无声
// 3.0 对 2.0），共用一张表会让其中一档系统性算错。
func tierRatio(modelName string, tier string) float64 {
	ratios, ok := tierRatiosByModel[strings.TrimSpace(modelName)]
	if !ok {
		ratios = fallbackTierRatios
	}
	ratio, ok := ratios[tier]
	if !ok || ratio <= 0 {
		return 1
	}
	return ratio
}

// firstNonEmpty 返回第一个非空字符串。
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// extractErrorMessage 从上游响应中尽力提取可读错误原因。
//
// 覆盖三种形状：fal 队列的 {"error":{"message"}}、七牛网关的同构体、
// 以及 FastAPI 风格的 {"detail":"..."}。
func extractErrorMessage(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	var env errorEnvelope
	if err := json.Unmarshal(body, &env); err == nil && env.Error != nil {
		if msg := strings.TrimSpace(env.Error.Message); msg != "" {
			return msg
		}
	}
	var detail struct {
		Detail any `json:"detail"`
	}
	if err := json.Unmarshal(body, &detail); err == nil && detail.Detail != nil {
		if s, ok := detail.Detail.(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func toInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case float32:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(n), 64); err == nil {
			return int(f)
		}
	}
	return 0
}

func toBool(v any) (bool, bool) {
	switch b := v.(type) {
	case bool:
		return b, true
	case string:
		parsed, err := strconv.ParseBool(strings.TrimSpace(b))
		if err != nil {
			return false, false
		}
		return parsed, true
	case float64:
		return b != 0, true
	}
	return false, false
}
