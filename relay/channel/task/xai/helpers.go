package xai

import (
	"math"
	"strconv"
	"strings"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/samber/lo"
)

// 官方枚举与范围，取自 xai_sdk/proto/v6/video_pb2.pyi。
const (
	resolution480p  = "480p"
	resolution720p  = "720p"
	resolution1080p = "1080p"

	maxDurationSeconds = 15
	defaultAspectRatio = "16:9"

	maxKeyframes       = 4
	maxReferenceAudios = 3
	maxReferenceImages = 7
)

// officialAspectRatios 是官方 VideoAspectRatio 的 7 个枚举值及其宽高比。
var officialAspectRatios = []struct {
	name  string
	ratio float64
}{
	{"1:1", 1.0 / 1.0},
	{"16:9", 16.0 / 9.0},
	{"9:16", 9.0 / 16.0},
	{"4:3", 4.0 / 3.0},
	{"3:4", 3.0 / 4.0},
	{"3:2", 3.0 / 2.0},
	{"2:3", 2.0 / 3.0},
}

// SizeToResolution 按短边选官方分辨率档。
//
// 按短边而非长边判定：横屏 854x480 与竖屏 480x854 都是 480p，方向不影响档位。
// 上游 PR #4217 用 `maxDim >= 1920 → 1080p 否则 720p`，854x480 会命中 720p，
// 480p 档永远取不到。
func SizeToResolution(size string) string {
	w, h, ok := parseSize(size)
	if !ok {
		return resolution480p
	}

	shortSide := min(w, h)
	switch {
	case shortSide >= 1080:
		return resolution1080p
	case shortSide >= 720:
		return resolution720p
	default:
		return resolution480p
	}
}

// ResolveDuration 推导发往上游的 duration，优先级 metadata.duration > req.Duration > req.Seconds。
//
// 返回 nil 表示不发该字段，由上游用服务端默认值。
// 超过官方上限 15 秒截断而不报错 —— 让上游按合法值出片优于直接拒绝用户请求。
// 负数视为未指定。
//
// 注意 TaskSubmitReq.Duration 是非指针 int，客户端不传即为 0，无法与「显式传 0」
// 区分，所以显式 0 只能从 metadata.duration 识别；req.Duration == 0 一律视为未指定。
func ResolveDuration(req *relaycommon.TaskSubmitReq) *int {
	if req == nil {
		return nil
	}

	if v, ok := metadataDuration(req.Metadata); ok {
		return lo.ToPtr(clampDuration(v))
	}
	if req.Duration > 0 {
		return lo.ToPtr(clampDuration(req.Duration))
	}
	if sec, err := strconv.Atoi(strings.TrimSpace(req.Seconds)); err == nil && sec > 0 {
		return lo.ToPtr(clampDuration(sec))
	}
	return nil
}

// ResolveAspectRatio 从请求尺寸推导最接近的官方宽高比枚举值。
//
// 按 log(w/h) 的绝对距离选最近：对数距离让 3:2 与 2:3 这类互为倒数的档对称，
// 直接比 w/h 的差值会偏向大于 1 的那一侧。
func ResolveAspectRatio(size string) string {
	w, h, ok := parseSize(size)
	if !ok {
		return defaultAspectRatio
	}

	target := math.Log(float64(w) / float64(h))
	best, bestDist := defaultAspectRatio, math.Inf(1)
	for _, candidate := range officialAspectRatios {
		if dist := math.Abs(target - math.Log(candidate.ratio)); dist < bestDist {
			best, bestDist = candidate.name, dist
		}
	}
	return best
}

// ExtractImageRef 提取首帧图，无图时返回 nil。
//
// 刻意不接受 *RelayInfo 参数：PR #4217 的同名函数无条件写 info.Action，
// 而 EstimateBilling 调它时传 nil 导致解引用 panic。没有可解引用的指针就没有 panic 面，
// action 的设置留在 ValidateRequestAndSetAction 里（ValidateBasicTaskRequest 已处理）。
func ExtractImageRef(req *relaycommon.TaskSubmitReq) *mediaRef {
	if req == nil {
		return nil
	}

	// ValidateBasicTaskRequest 已把单图 req.Image 归一化进 req.Images，
	// 所以 Images 为主、Image 为兜底。官方一次只接受一个首帧 image。
	for _, candidate := range req.Images {
		if url := strings.TrimSpace(candidate); url != "" {
			return &mediaRef{URL: url}
		}
	}
	if url := strings.TrimSpace(req.Image); url != "" {
		return &mediaRef{URL: url}
	}
	return nil
}

func parseSize(size string) (width, height int, ok bool) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(size)), "x")
	if len(parts) != 2 {
		return 0, 0, false
	}
	w, errW := strconv.Atoi(strings.TrimSpace(parts[0]))
	h, errH := strconv.Atoi(strings.TrimSpace(parts[1]))
	if errW != nil || errH != nil || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}

// metadataDuration 读 metadata 中客户端显式指定的 duration。
// 第二个返回值区分「未指定」与「显式指定（含 0）」。
func metadataDuration(metadata map[string]any) (int, bool) {
	raw, exists := metadata["duration"]
	if !exists {
		return 0, false
	}
	switch v := raw.(type) {
	case float64:
		return int(v), true
	case int:
		return v, true
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return parsed, true
		}
	}
	return 0, false
}

func clampDuration(seconds int) int {
	if seconds > maxDurationSeconds {
		return maxDurationSeconds
	}
	if seconds < 0 {
		return 0
	}
	return seconds
}
