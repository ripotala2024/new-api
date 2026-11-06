package xai

import (
	"bytes"
	"fmt"
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel"
	taskcommon "github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"

	"github.com/gin-gonic/gin"
	"github.com/pkg/errors"
)

type TaskAdaptor struct {
	taskcommon.BaseBilling
	ChannelType int
	apiKey      string
	baseURL     string
}

func (a *TaskAdaptor) Init(info *relaycommon.RelayInfo) {
	a.ChannelType = info.ChannelType
	a.baseURL = info.ChannelBaseUrl
	a.apiKey = info.ApiKey
}

func (a *TaskAdaptor) ValidateRequestAndSetAction(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	return relaycommon.ValidateBasicTaskRequest(c, info, constant.TaskActionTextGenerate)
}

// text-to-video 与 image-to-video 不区分端点：同一个模型，只给 prompt 是文生，
// 额外给 image 则该图作为首帧。
func (a *TaskAdaptor) BuildRequestURL(info *relaycommon.RelayInfo) (string, error) {
	return fmt.Sprintf("%s/v1/videos/generations", a.baseURL), nil
}

func (a *TaskAdaptor) BuildRequestHeader(c *gin.Context, req *http.Request, info *relaycommon.RelayInfo) error {
	req.Header.Set("Authorization", "Bearer "+a.apiKey)
	req.Header.Set("Content-Type", "application/json")
	return nil
}

func (a *TaskAdaptor) BuildRequestBody(c *gin.Context, info *relaycommon.RelayInfo) (io.Reader, error) {
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return nil, errors.Wrap(err, "get_task_request_failed")
	}

	payload, err := a.convertToRequestPayload(&req, info)
	if err != nil {
		return nil, err
	}
	if info.UpstreamModelName == billing_setting.YunwuGrokLiteModel {
		info.UpstreamModelName = payload.Model
	}

	body, err := common.Marshal(payload)
	if err != nil {
		return nil, errors.Wrap(err, "marshal_request_body_failed")
	}
	return bytes.NewReader(body), nil
}

// convertToRequestPayload 把网关的 TaskSubmitReq 转成 xAI 的上游请求体。
//
// model 取 info.UpstreamModelName（渠道模型映射后的名字），不是 req.Model。
// 客户端 metadata 中的 seed / fps / n / storage_options 因 DTO 无对应字段而自然被丢弃。
func (a *TaskAdaptor) convertToRequestPayload(req *relaycommon.TaskSubmitReq, info *relaycommon.RelayInfo) (*videoGenerationRequest, error) {
	payload := &videoGenerationRequest{
		Model:  info.UpstreamModelName,
		Prompt: req.Prompt,
	}
	if payload.Model == billing_setting.YunwuGrokLiteModel {
		payload.Model = "grok-imagine-video-1.5-lite"
	}

	var meta struct {
		Resolution      string     `json:"resolution"`
		AspectRatio     string     `json:"aspect_ratio"`
		GenerateAudio   *bool      `json:"generate_audio"`
		User            string     `json:"user"`
		ReferenceImages []mediaRef `json:"reference_images"`
		LastFrame       *mediaRef  `json:"last_frame"`
		Keyframes       []keyframe `json:"keyframes"`
		ReferenceAudios []audioRef `json:"reference_audios"`
	}
	if err := taskcommon.UnmarshalMetadata(req.Metadata, &meta); err != nil {
		return nil, errors.Wrap(err, "invalid_metadata")
	}

	// resolution / aspect_ratio 优先用客户端显式指定的 metadata 值，未指定时从 req.Size 推导。
	// resolution 必须经 effectiveResolution 推导后再发出，与 EstimateBilling 共用同一入口，
	// 否则会出现「按 1080p 预扣而实发 720p」的计费漂移。
	requested := taskcommon.DefaultString(meta.Resolution, SizeToResolution(req.Size))
	capabilityModel := info.UpstreamModelName
	if info.OriginModelName == billing_setting.YunwuGrokLiteModel {
		capabilityModel = billing_setting.YunwuGrokLiteModel
	}
	payload.Resolution = effectiveResolution(capabilityModel, requested, hasReferenceImages(req))
	payload.AspectRatio = taskcommon.DefaultString(meta.AspectRatio, ResolveAspectRatio(req.Size))
	payload.Duration = ResolveDuration(req)
	if info.OriginModelName == billing_setting.YunwuGrokLiteModel {
		if payload.Duration == nil {
			seconds := defaultEstimateSeconds
			payload.Duration = &seconds
		}
		if *payload.Duration <= 0 {
			return nil, fmt.Errorf("duration must be positive")
		}
		switch payload.Resolution {
		case resolution480p, resolution720p, resolution1080p:
		default:
			return nil, fmt.Errorf("resolution must be 480p, 720p or 1080p")
		}
	}
	payload.GenerateAudio = meta.GenerateAudio
	payload.User = meta.User
	payload.Image = ExtractImageRef(req)
	payload.ReferenceImages = truncate(meta.ReferenceImages, maxReferenceImages)

	// 超限一律截断不报错，与 duration 超上限的处置一致：让上游按合法值出片
	// 优于拒绝用户请求。
	if supportsExclusiveFields(capabilityModel) {
		payload.LastFrame = meta.LastFrame
		payload.Keyframes = truncate(validKeyframes(meta.Keyframes, payload.Duration), maxKeyframes)
		payload.ReferenceAudios = truncate(meta.ReferenceAudios, maxReferenceAudios)
	}

	return payload, nil
}

// validKeyframes 丢弃违反官方约束 0 < timestamp_s < duration 的条目。
// duration 未指定时只校验下界。
func validKeyframes(keyframes []keyframe, duration *int) []keyframe {
	valid := make([]keyframe, 0, len(keyframes))
	for _, kf := range keyframes {
		if kf.TimestampS <= 0 {
			continue
		}
		if duration != nil && kf.TimestampS >= float64(*duration) {
			continue
		}
		valid = append(valid, kf)
	}
	if len(valid) == 0 {
		return nil
	}
	return valid
}

func truncate[T any](items []T, limit int) []T {
	if len(items) > limit {
		return items[:limit]
	}
	return items
}

func (a *TaskAdaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (*http.Response, error) {
	return channel.DoTaskApiRequest(a, c, info, requestBody)
}

func (a *TaskAdaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (taskID string, taskData []byte, taskErr *dto.TaskError) {
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		taskErr = service.TaskErrorWrapper(err, "read_response_body_failed", http.StatusInternalServerError)
		return
	}
	_ = resp.Body.Close()

	var submitResp submitResponse
	if err := common.Unmarshal(responseBody, &submitResp); err != nil {
		taskErr = service.TaskErrorWrapper(errors.Wrapf(err, "body: %s", responseBody), "unmarshal_response_body_failed", http.StatusInternalServerError)
		return
	}

	if submitResp.RequestID == "" {
		// 带上上游的真实原因，便于用户看到「prompt too long」而不只是「request_id is empty」。
		reason := firstNonEmpty(extractErrorMessage(responseBody), "request_id is empty")
		taskErr = service.TaskErrorWrapper(fmt.Errorf("%s", reason), "invalid_response", http.StatusInternalServerError)
		return
	}

	// 返回给客户端的 ID 用公开 task_xxxx，不暴露上游真实 request_id。
	c.JSON(http.StatusOK, gin.H{"request_id": info.PublicTaskID, "task_id": info.PublicTaskID})
	return submitResp.RequestID, responseBody, nil
}

func (a *TaskAdaptor) FetchTask(baseUrl, key string, body map[string]any, proxy string) (*http.Response, error) {
	taskID, ok := body["task_id"].(string)
	if !ok {
		return nil, fmt.Errorf("invalid task_id")
	}

	req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/v1/videos/%s", baseUrl, taskID), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)

	client, err := service.GetHttpClientWithProxy(proxy)
	if err != nil {
		return nil, fmt.Errorf("new proxy http client failed: %w", err)
	}
	return client.Do(req)
}

func (a *TaskAdaptor) ParseTaskResult(respBody []byte) (*relaycommon.TaskInfo, error) {
	var resp videoStatusResponse
	if err := common.Unmarshal(respBody, &resp); err != nil {
		return nil, errors.Wrap(err, "unmarshal task result failed")
	}

	taskResult := relaycommon.TaskInfo{Code: 0}
	if resp.Video != nil && resp.Video.Duration > 0 {
		taskResult.UsageFacts = map[string]any{"seconds": float64(resp.Video.Duration)}
	}

	// 审核拦截的判定必须在「有 url 即成功」之前：被拦截的内容即便上游同时给了 url
	// 也不应作为成功交付。
	if isModerationBlocked(&resp) {
		taskResult.Status = model.TaskStatusSuccess
		taskResult.Reason = "video did not respect moderation rules; url is not available (charged by upstream)"
		return &taskResult, nil
	}

	switch resp.Status {
	case "pending":
		taskResult.Status = model.TaskStatusQueued
	case "done":
		taskResult.Status = model.TaskStatusSuccess
		if resp.Video != nil {
			taskResult.Url = resp.Video.URL
		}
	case "failed":
		taskResult.Status = model.TaskStatusFailure
		taskResult.Reason = firstNonEmpty(extractErrorMessage(respBody), "task failed")
	case "expired":
		taskResult.Status = model.TaskStatusFailure
		taskResult.Reason = firstNonEmpty(extractErrorMessage(respBody), "task expired")
	default:
		// status 字段可能完全缺失（Vercel 官方 SDK 实现了同样的兜底；上游 PR #5927
		// 记录 sora 逻辑曾因此把刚提交的 xAI 任务误判为 FAILURE）。
		//
		// 绝不留空状态：轮询对空状态会尝试按错误格式解析并最终置为 FailTaskInfo → 全额退款。
		if resp.Video != nil && resp.Video.URL != "" {
			taskResult.Status = model.TaskStatusSuccess
			taskResult.Url = resp.Video.URL
		} else {
			taskResult.Status = model.TaskStatusInProgress
		}
	}

	if resp.Progress > 0 && resp.Progress < 100 {
		taskResult.Progress = fmt.Sprintf("%d%%", resp.Progress)
	}

	return &taskResult, nil
}

// isModerationBlocked 判定内容审核拦截。
//
// 官方语义：HTTP 200、status 为 done、但 video.url 不可用，而 xAI 照样收费
// （上游官方插件注释称 "Usage Guidelines Violation Fee"）。
//
// 处置为「已收费的终态」：返回 TaskStatusSuccess 而非 FAILURE。这偏离了 spec 原文的
// 「失败态 + 仍按 cost 结算」，因为本仓库做不到 ——
//   - service/task_polling.go 的 TaskStatusFailure 分支无条件 shouldRefund = true，
//     走 RefundTaskQuota 全额退款；
//   - settleTaskBillingOnComplete（含 AdjustBillingOnComplete 调用）只在 shouldSettle
//     为真时执行，而 shouldSettle 只在 TaskStatusSuccess 分支置位。
//
// 即返回 FAILURE ⇒ 必定全额退款且 AdjustBillingOnComplete 根本不会被调用，
// 正是「xAI 已收费而平台退款、净亏」要防的情形。
//
// 返回 Success 且 Url 留空后，轮询会落 taskcommon.BuildProxyURL(task.TaskID)，
// 用户取视频时拿到代理 URL 而上游无内容，行为与「生成失败但已计费」一致。
//
// 用 *bool 区分「上游未返回该字段」（nil，不触发）与「显式 false」。
func isModerationBlocked(resp *videoStatusResponse) bool {
	return resp.Video != nil &&
		resp.Video.RespectModeration != nil &&
		!*resp.Video.RespectModeration
}

func firstNonEmpty(primary, fallback string) string {
	if primary != "" {
		return primary
	}
	return fallback
}

func (a *TaskAdaptor) GetModelList() []string {
	return ModelList
}

func (a *TaskAdaptor) GetChannelName() string {
	return ChannelName
}
