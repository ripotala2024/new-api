package qiniuvideo

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

// resolveDuration 解析客户端请求的出片秒数。
//
// 优先级：duration（整数）> seconds（字符串，OpenAI 风格）> metadata.duration。
// 全部缺失时返回 0，由调用方决定是否套用 defaultDurationSeconds。
func resolveDuration(req *relaycommon.TaskSubmitReq) int {
	seconds, _ := parseRequestedDuration(req)
	return seconds
}

func parseRequestedDuration(req *relaycommon.TaskSubmitReq) (int, error) {
	if req == nil {
		return 0, nil
	}
	if req.Duration != 0 {
		seconds, err := boundedDuration(req.Duration)
		return int(seconds), err
	}
	if strings.TrimSpace(req.Seconds) != "" {
		seconds, err := boundedDuration(req.Seconds)
		if seconds != 0 || err != nil {
			return int(seconds), err
		}
	}
	seconds, err := boundedDuration(req.Metadata["duration"])
	return int(seconds), err
}

func boundedDuration(value any) (float64, error) {
	if value == nil {
		return 0, nil
	}
	var seconds float64
	var err error
	switch v := value.(type) {
	case int:
		seconds = float64(v)
	case int64:
		seconds = float64(v)
	case float64:
		seconds = v
	case float32:
		seconds = float64(v)
	case string:
		seconds, err = strconv.ParseFloat(strings.TrimSpace(v), 64)
	case json.Number:
		seconds, err = v.Float64()
	default:
		err = fmt.Errorf("invalid duration type %T", v)
	}
	if err != nil || math.IsNaN(seconds) || seconds < 0 || seconds > relaycommon.MaxTaskDurationSeconds {
		return 0, fmt.Errorf("duration must be a number between 0 and %d seconds", relaycommon.MaxTaskDurationSeconds)
	}
	return seconds, nil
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
		return url.PathEscape(base)
	}
	return url.PathEscape(base) + "/" + url.PathEscape(variant)
}

// queryModelPath 返回任务查询用的路径片段，始终是基础模型名。
//
// 上游提交 veo3.1/fast 后，返回的 response_url 指向 veo3.1 而非 veo3.1/fast；
// 用提交路径去查会 404，因此这里必须剥掉变体后缀。
func queryModelPath(modelName string) string {
	base, _ := splitModelVariant(modelName)
	return base
}

func isQueuePathSegment(value string) bool {
	return value != "" && value != "." && value != ".." &&
		strings.TrimSpace(value) == value && !strings.ContainsAny(value, "/?#\\")
}

// resolveGenerateAudio 解析是否需要音轨。
//
// 返回 nil 表示未指定音轨。请求和计费均沿用上游默认有声。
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
					return sizeToResolution(s)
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
		switch s {
		case "720", "720p":
			return "720p"
		case "1080", "1080p":
			return "1080p"
		case "2160", "2160p", "4k":
			return "4k"
		}
		return s
	}
	w, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return s
	}
	h, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return s
	}
	// 用长边识别档位，横屏与竖屏采用相同的分辨率计费。
	if h > w {
		w = h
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

// resolveTier 按音频与 720p/1080p/4K 解析六档计费。
// audioEnabled 为 nil 时跟随上游默认有声，与 buildRequestPayload 一致。
func resolveTier(audioEnabled *bool, resolution string) string {
	audio := true
	if audioEnabled != nil {
		audio = *audioEnabled
	}
	resolution = sizeToResolution(resolution)
	fourK := is4K(resolution)
	switch {
	case audio && fourK:
		return tierAudio4K
	case !audio && fourK:
		return tierSilent4K
	case audio && resolution == "1080p":
		return tierAudio1080p
	case resolution == "1080p":
		return tierSilent1080p
	case audio:
		return tierAudioSD
	default:
		return tierSilentSD
	}
}

// tierRatio 返回相对该模型无声 720p 基准单价的倍率。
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
	if err := common.Unmarshal(body, &env); err == nil && env.Error != nil {
		if msg := strings.TrimSpace(env.Error.Message); msg != "" {
			return msg
		}
	}
	var detail struct {
		Detail any `json:"detail"`
	}
	if err := common.Unmarshal(body, &detail); err == nil && detail.Detail != nil {
		if s, ok := detail.Detail.(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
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
