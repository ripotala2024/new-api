package doubao

import (
	"math"
	"strings"
)

var ModelList = []string{
	"doubao-seedance-1-0-pro-250528",
	"doubao-seedance-1-0-lite-t2v",
	"doubao-seedance-1-0-lite-i2v",
	"doubao-seedance-1-5-pro-251215",
	"doubao-seedance-2-0-260128",
	"doubao-seedance-2-0-fast-260128",
	"doubao-seedance-2-0-mini-260615",
	"doubao-seedance-2-5-260628",
}

var ChannelName = "doubao-video"

// modelPrefix 标识 Seedance 系列。未登记的新模型（如将来的 3.0）靠它命中
// defaultVideoProfile，从而无需改代码即可被受理并产出计费事实。
const modelPrefix = "doubao-seedance"

// seedanceResolutions 是 Ark 全部输出分辨率档，按像素量升序。
var seedanceResolutions = []string{"480p", "720p", "1080p", "4k"}

// videoProfile 描述模型的协议能力（来自 Ark 模型列表，不是价格）：
// 支持的分辨率档、最长时长、是否接受参考视频输入、是否单独计价音频输出。
type videoProfile struct {
	resolutions []string
	maxDuration int
	videoInput  bool
	audio       bool
}

// defaultVideoProfile 是未登记模型的兜底能力：放开全部分辨率档，
// 不替上游做拒绝判断（真不支持时上游自会报错），保证新模型开箱可用。
var defaultVideoProfile = videoProfile{resolutions: seedanceResolutions, maxDuration: 30, videoInput: true}

var videoProfiles = map[string]videoProfile{
	"doubao-seedance-1-0-pro-250528":  {resolutions: []string{"480p", "720p", "1080p"}, maxDuration: 12},
	"doubao-seedance-1-0-lite-t2v":    {resolutions: []string{"480p", "720p", "1080p"}, maxDuration: 12},
	"doubao-seedance-1-0-lite-i2v":    {resolutions: []string{"480p", "720p", "1080p"}, maxDuration: 12},
	"doubao-seedance-1-5-pro-251215":  {resolutions: []string{"480p", "720p", "1080p"}, maxDuration: 12, audio: true},
	"doubao-seedance-2-0-260128":      {resolutions: seedanceResolutions, maxDuration: 15, videoInput: true},
	"doubao-seedance-2-0-fast-260128": {resolutions: []string{"480p", "720p"}, maxDuration: 15, videoInput: true},
	"doubao-seedance-2-0-mini-260615": {resolutions: []string{"480p", "720p"}, maxDuration: 15, videoInput: true},
	"doubao-seedance-2-5-260628":      {resolutions: []string{"480p", "720p", "1080p"}, maxDuration: 30, videoInput: true},
}

// GetVideoProfile 返回模型的能力档案；未登记模型回退到兜底档案。
func GetVideoProfile(modelName string) videoProfile {
	if profile, ok := videoProfiles[strings.TrimSpace(modelName)]; ok {
		return profile
	}
	return defaultVideoProfile
}

// IsSeedanceModel 判断模型是否属于 Seedance 系列（含未登记的新版本）。
func IsSeedanceModel(modelName string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(modelName)), modelPrefix)
}

// videoPriceKey 价格表的键。分辨率用字符串而非布尔位，新增档位（如 8k）
// 只需加数据，不必改结构体。空 resolution 表示基准档（480p/720p）。
type videoPriceKey struct {
	resolution string
	hasVideo   bool
}

// videoPriceTable 各模型在不同 (输出分辨率档, 是否含视频输入) 下的单价（元/百万 token）。
// 零值键 {基准档, 不含视频} 为基准价，等于管理员应配置的 ModelRatio；
// 计费时取 实际单价/基准价 作为 OtherRatio。
//
// 仅登记已核实的火山官方价格。1.0/1.5 系列的分档单价尚未核实，故不在此表中——
// 它们按基准单价 × 真实 token 量计费（token 量本身已随分辨率变化），
// 需要分档折扣时请用用量表达式配置，不要在此猜测数字。
var videoPriceTable = map[string]map[videoPriceKey]float64{
	"doubao-seedance-2-0-260128": {
		{}:                                    46.0,
		{hasVideo: true}:                      28.0,
		{resolution: "1080p"}:                 51.0,
		{resolution: "1080p", hasVideo: true}: 31.0,
		{resolution: "4k"}:                    26.0,
		{resolution: "4k", hasVideo: true}:    16.0,
	},
	"doubao-seedance-2-0-fast-260128": {
		{}:               37.0,
		{hasVideo: true}: 22.0,
	},
	"doubao-seedance-2-0-mini-260615": {
		{}:               23.0,
		{hasVideo: true}: 14.0,
	},
	// doubao-seedance-2-5-260628 的分档单价暂不登记：其基准档与 1080p 档在官方
	// 价目表里属于不同价格基准（基准档比例 42/70，1080p 档比例 11.7/10.7），
	// 无法用单一基准价的表结构如实表达。核实官方价目表后再补，期间按基准单价
	// × 真实 token 量计费，或用用量表达式配置分档。
}

// normalizeResolution 把请求里的分辨率归一到价格表的档位键。
// 基准档（480p/720p）与无法识别的值都归到零值键。
func normalizeResolution(resolution string) string {
	res := strings.ToLower(strings.TrimSpace(resolution))
	for _, known := range seedanceResolutions {
		if res == known && known != "480p" && known != "720p" {
			return known
		}
	}
	return ""
}

// GetVideoInputRatio 返回指定模型在给定输出分辨率/是否含视频输入下，相对基准价的计费倍率。
// 第二个返回值表示该模型是否配置了价格表；倍率为 1.0 时调用方可忽略该 OtherRatio。
func GetVideoInputRatio(modelName, resolution string, hasVideo bool) (float64, bool) {
	prices, ok := videoPriceTable[strings.TrimSpace(modelName)]
	base := prices[videoPriceKey{}] // 零值键 = {基准档, 不含视频} 基准价
	if !ok || base <= 0 {
		return 0, false
	}
	price, ok := prices[videoPriceKey{resolution: normalizeResolution(resolution), hasVideo: hasVideo}]
	if !ok {
		// 未配置的组合（如 fast 无 1080p/4k，上游会自行报错）按基准价计费即可。
		return 1.0, true
	}
	return price / base, true
}

// resolutionMaxPixels 返回各分辨率档 16:9 的最大像素尺寸。
// 请求未给出或给出自适应比例时用它估算，宁可高估不低估。
func resolutionMaxPixels(resolution string) (int, int) {
	switch strings.ToLower(strings.TrimSpace(resolution)) {
	case "480p":
		return 854, 480
	case "1080p":
		return 1920, 1080
	case "4k":
		return 3840, 2160
	default:
		return 1280, 720
	}
}

// EstimateTokens 按 Ark 官方公式估算计费 token：tokens = 秒 × 宽 × 高 × 24 / 1024。
// 分辨率同时决定 token 量（1080p 约为 720p 的 2.25 倍），因此预扣必须带上它，
// 否则预扣与实际严重脱节，只能依赖上游回传 token 兜底。
// 不计入参考视频的输入时长，完成阶段会用上游真实用量覆盖。
func EstimateTokens(seconds float64, resolution string) float64 {
	width, height := resolutionMaxPixels(resolution)
	if seconds <= 0 {
		return 0
	}
	return seconds * float64(width) * float64(height) * 24 / 1024
}

// ResolveSeconds 归一化请求时长：缺失、非正或 -1（由模型自选时长）时，
// 保守取该模型的最长时长，避免预扣不足。
func ResolveSeconds(stated float64, frames int, profile videoProfile) float64 {
	seconds := stated
	if seconds <= 0 || math.IsNaN(seconds) {
		if frames > 0 {
			seconds = math.Floor(float64(frames) / 24)
		} else {
			seconds = float64(profile.maxDuration)
		}
	}
	if seconds <= 0 {
		seconds = 5
	}
	return math.Min(seconds, 3600)
}

// ResolveResolution 返回用于估算的分辨率档。请求把分辨率留给 Ark 决定时，
// 取该模型 1080p 及以下的最高档（而非 4k），与官方默认行为一致；
// 完成阶段会用真实分辨率覆盖。
func ResolveResolution(requested string, profile videoProfile) string {
	res := strings.ToLower(strings.TrimSpace(requested))
	for _, known := range profile.resolutions {
		if res == known {
			return known
		}
	}
	// WxH 形式按其像素量归档，无法识别则取默认档。
	for _, candidate := range []string{"1080p", "720p", "480p"} {
		for _, allowed := range profile.resolutions {
			if candidate == allowed {
				return candidate
			}
		}
	}
	if len(profile.resolutions) > 0 {
		return profile.resolutions[len(profile.resolutions)-1]
	}
	return "720p"
}
