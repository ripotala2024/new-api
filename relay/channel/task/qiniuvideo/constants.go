package qiniuvideo

import "sort"

// 七牛 AI 推理平台的 fal.ai 兼容队列协议常量。
//
// 七牛同时暴露了三套互不相通的视频路由，veo 只能走 fal 队列这一套：
//   - /v1/videos             厂商白名单，只接受 sora / kling 前缀的模型，veo 报
//     "unsupported model vendor"
//   - /v1/videos/generations  接受 veo 的 Vertex 风格请求体并返回 chatvideo- 前缀的
//     任务 ID，但任务永久停留在 Queued，且会占满并发槽导致后续
//     提交 429
//   - /queue/fal-ai/{model}   本适配器使用的路径，返回 qvideo- 前缀 ID，正常出片
const (
	// queuePathPrefix 是 fal 队列的提交路径前缀，模型名直接拼在后面。
	queuePathPrefix = "/queue/fal-ai/"

	// requestsPathSegment 用于拼接状态与结果查询地址。
	requestsPathSegment = "/requests/"

	// statusPathSuffix 查询进度，未完成返回 202，完成返回 200。
	statusPathSuffix = "/status"
)

// fal 队列的任务状态取值。
const (
	statusInQueue    = "IN_QUEUE"
	statusInProgress = "IN_PROGRESS"
	statusCompleted  = "COMPLETED"
	statusFailed     = "FAILED"
	statusError      = "ERROR"
)

// 计费档位按音频与分辨率拆分；SD 标识保留用于 720p。
const (
	tierAudioSD     = "audio_sd"
	tierSilentSD    = "silent_sd"
	tierAudio1080p  = "audio_1080p"
	tierSilent1080p = "silent_1080p"
	tierAudio4K     = "audio_4k"
	tierSilent4K    = "silent_4k"
)

// 倍率以各模型的无声 720p 为基准，按 Google 官方 USD 价目表计算：
// https://cloud.google.com/model-garden/pricing#veo
// fast：无声 720p/1080p/4K = $0.08/$0.10/$0.25，有声 = $0.10/$0.12/$0.30。
// 标准：无声 720p/1080p/4K = $0.20/$0.20/$0.40，有声 = $0.40/$0.40/$0.60。
// 最终扣费 = 后台 ModelPrice × seconds × tier；对齐官方价时基准填 fast 0.08、标准 0.20。
var tierRatiosByModel = map[string]map[string]float64{
	"veo3.1-fast": {
		tierSilentSD:    1.0,
		tierAudioSD:     1.25,
		tierSilent1080p: 1.25,
		tierAudio1080p:  1.5,
		tierSilent4K:    3.125,
		tierAudio4K:     3.75,
	},
	"veo3.1": {
		tierSilentSD:    1.0,
		tierAudioSD:     2.0,
		tierSilent1080p: 1.0,
		tierAudio1080p:  2.0,
		tierSilent4K:    2.0,
		tierAudio4K:     3.0,
	},
}

// 未登记模型沿用 fast 倍率；新增模型必须同步登记自己的倍率表。
var fallbackTierRatios = tierRatiosByModel["veo3.1-fast"]

// defaultDurationSeconds 是上游在请求未显式指定时长时的实际出片时长。
//
// 实测：不传时长参数提交，返回视频 duration=8。预扣费必须按这个值兜底，
// 否则未指定时长的请求会被少扣 8 倍。
const defaultDurationSeconds = 8

// supportedDurations 是上游接受的全部时长档位，必须升序。
//
// 实测提交 duration:"1" 被拒：duration must be one of: 4s, 6s, 8s。
// 不存在 1~3 秒档，最低 4 秒。
var supportedDurations = []int{4, 6, 8}

// resolution4KThreshold 判定是否进入 4K 档的最小宽度。
const resolution4KThreshold = 3000

// modelVariantSuffixes 列出需要折成子路径的模型后缀。
//
// 上游提交路径用斜杠分隔变体：veo3.1-fast 对应 /queue/fal-ai/veo3.1/fast，
// 写成 veo3.1-fast 会 404。而任务查询路径只认基础模型名 veo3.1
// （上游 response_url 里不含 /fast），所以提交与查询必须分开拼。
var modelVariantSuffixes = []string{"-fast"}

// supportedAspectRatios 是上游接受的全部画面比例。
//
// 非法值上游会直接 400（"aspect_ratio must be one of: 16:9, 9:16"），且该
// 失败发生在提交阶段、不会生成 task_id，因此必须在本地拦截——否则请求白跑
// 一趟上游，排查时也只能翻容器日志。
var supportedAspectRatios = []string{"16:9", "9:16"}

// supportedResolutions 是上游接受的全部分辨率写法（小写）。
//
// 计费只区分是否 4K（见 tierRatiosByModel），但上游对取值本身有枚举校验，
// 同样需要本地前置拦截。
var supportedResolutions = []string{"720p", "1080p", "4k"}

// PerSecondBillingModels 返回按「每秒单价 × 档位倍率」计费的模型名，已排序。
//
// 供 /api/status 暴露给前端判断价格输入框的单位文案。必须由本包导出而非前端
// 猜测：前端早期用「不在 TASK_PRICE_PATCH 白名单内即按秒」反推，会把其他渠道
// 真按次的模型（如 veo-3.0-*）也误标成按秒乘倍率。
func PerSecondBillingModels() []string {
	models := make([]string, 0, len(tierRatiosByModel))
	for name := range tierRatiosByModel {
		models = append(models, name)
	}
	sort.Strings(models)
	return models
}
