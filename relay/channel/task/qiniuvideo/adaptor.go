package qiniuvideo

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel"
	taskcommon "github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// TaskAdaptor 对接七牛 AI 推理平台的 fal.ai 兼容队列协议。
//
// 与仓库内其他视频适配器的三处结构性差异：
//  1. 模型名拼在 URL 路径里（/queue/fal-ai/{model}），不在请求体
//  2. Authorization 头不带 Bearer 前缀（上游同时接受裸值与 Bearer，取裸值以对齐官方示例）
//  3. 状态与结果分属两个地址：{id}/status 查进度，{id} 取结果
type TaskAdaptor struct {
	taskcommon.BaseBilling
	apiKey  string
	baseURL string
}

var _ channel.TaskAdaptor = (*TaskAdaptor)(nil)

func (a *TaskAdaptor) Init(info *relaycommon.RelayInfo) {
	a.baseURL = strings.TrimRight(info.ChannelBaseUrl, "/")
	a.apiKey = info.ApiKey
}

func (a *TaskAdaptor) ValidateRequestAndSetAction(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	if taskErr := relaycommon.ValidateBasicTaskRequest(c, info, constant.TaskActionTextToVideo); taskErr != nil {
		return taskErr
	}
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
	}
	if _, err := parseRequestedDuration(&req); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_seconds", http.StatusBadRequest)
	}
	return validateUpstreamEnums(&req)
}

// validateUpstreamEnums 前置拦截上游有枚举校验的参数。
//
// 这两个值由客户端经 metadata 原样透传给上游，非法值上游会在提交阶段 400。
// 那种失败不生成 task_id，既不落 tasks 表也不产生消费日志，客户报障时后台
// 查不到任何痕迹（实测 aspect_ratio='INVALID' 即如此）。在本地拦下可以省掉
// 一次无效上游往返，并给出比上游英文报错更明确的提示。
func validateUpstreamEnums(req *relaycommon.TaskSubmitReq) *dto.TaskError {
	if ratio := resolveAspectRatio(req); ratio != "" &&
		!slices.Contains(supportedAspectRatios, ratio) {
		return service.TaskErrorWrapperLocal(
			fmt.Errorf("aspect_ratio 仅支持 %s，收到 %q",
				strings.Join(supportedAspectRatios, "、"), ratio),
			"invalid_aspect_ratio", http.StatusBadRequest)
	}
	if res := resolveResolution(req); res != "" &&
		!slices.Contains(supportedResolutions, res) {
		return service.TaskErrorWrapperLocal(
			fmt.Errorf("resolution 仅支持 %s，收到 %q",
				strings.Join(supportedResolutions, "、"), res),
			"invalid_resolution", http.StatusBadRequest)
	}
	return nil
}

// BuildRequestURL 把模型名拼进路径。
//
// 上游用 veo3.1 / veo3.1-fast 这类短名，与模型广场展示的
// Veo-3.1-Fast-Generate-001 不同；该转换交由渠道的模型映射配置完成，
// 此处直接使用映射后的 UpstreamModelName。
func (a *TaskAdaptor) BuildRequestURL(info *relaycommon.RelayInfo) (string, error) {
	modelName := strings.TrimSpace(info.UpstreamModelName)
	if modelName == "" {
		return "", errors.New("upstream model name is empty")
	}
	if !isQueuePathSegment(modelName) || !isQueuePathSegment(queryModelPath(modelName)) {
		return "", errors.New("invalid Qiniu upstream model name")
	}
	return a.baseURL + queuePathPrefix + submitModelPath(modelName), nil
}

// BuildRequestHeader 设置认证头。
//
// 上游对 Authorization 的三种形式（裸 key、Bearer、Key 前缀）均接受，
// 这里取裸值以对齐七牛官方示例。
func (a *TaskAdaptor) BuildRequestHeader(_ *gin.Context, req *http.Request, _ *relaycommon.RelayInfo) error {
	req.Header.Set("Authorization", a.apiKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	return nil
}

func (a *TaskAdaptor) BuildRequestBody(c *gin.Context, _ *relaycommon.RelayInfo) (io.Reader, error) {
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return nil, fmt.Errorf("get_task_request_failed: %w", err)
	}

	payload := buildRequestPayload(&req)

	body, err := common.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal_request_body_failed: %w", err)
	}
	return bytes.NewReader(body), nil
}

// buildRequestPayload 构造上游请求体。
//
// generate_audio 一律显式下传：上游在该字段缺失时默认生成音轨并按有声档
// 计费，而计费侧 resolveTier 对 nil 同样按有声处理。两处必须同源，
// 否则会出现「按无声价预扣、按有声出片」的净亏。
func buildRequestPayload(req *relaycommon.TaskSubmitReq) *submitRequest {
	payload := &submitRequest{
		Prompt:      req.Prompt,
		Duration:    formatDuration(resolveDuration(req)),
		Resolution:  resolveResolution(req),
		AspectRatio: resolveAspectRatio(req),
	}

	audio := resolveGenerateAudio(req)
	if audio == nil {
		// 未表态时跟随上游默认（有声），显式写出以便上游行为变更时本地仍可控。
		enabled := true
		audio = &enabled
	}
	payload.GenerateAudio = audio

	if img := firstNonEmpty(req.Image, req.InputReference); img != "" {
		payload.ImageURL = img
	} else if len(req.Images) > 0 {
		payload.ImageURL = req.Images[0]
	}

	return payload
}

func resolveAspectRatio(req *relaycommon.TaskSubmitReq) string {
	if req == nil || req.Metadata == nil {
		return ""
	}
	for _, key := range []string{"aspect_ratio", "aspectRatio"} {
		if v, ok := req.Metadata[key].(string); ok {
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		}
	}
	return ""
}

func (a *TaskAdaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (*http.Response, error) {
	return channel.DoTaskApiRequest(a, c, info, requestBody)
}

// GetModelList 返回七牛 fal 队列已验证可用的 veo 模型短名。
//
// 这些是 URL 路径里使用的名字，与模型广场展示的 Veo-3.1-Fast-Generate-001
// 不同，两者的映射由渠道的模型重定向配置完成。
func (a *TaskAdaptor) GetModelList() []string {
	return []string{"veo3.1", "veo3.1-fast"}
}

func (a *TaskAdaptor) GetChannelName() string {
	return "qiniu_video"
}

func (a *TaskAdaptor) ParseResponse(_ *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*channel.TaskSubmitResponse, *dto.TaskError) {
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, service.TaskErrorWrapper(err, "read_response_body_failed", http.StatusBadGateway)
	}

	var submitResp submitResponse
	if err := common.Unmarshal(responseBody, &submitResp); err != nil {
		return nil, service.TaskErrorWrapper(err, "unmarshal_response_body_failed", http.StatusBadGateway)
	}

	if !isQueuePathSegment(submitResp.RequestID) {
		reason := firstNonEmpty(extractErrorMessage(responseBody), "invalid or missing request_id")
		return nil, service.TaskErrorWrapper(errors.New(reason), "invalid_response", http.StatusBadGateway)
	}

	// 对客户端只暴露平台任务 ID，不透上游 request_id。
	return &channel.TaskSubmitResponse{
		UpstreamTaskID: submitResp.RequestID,
		TaskData:       responseBody,
		ClientResponse: gin.H{"request_id": info.PublicTaskID, "task_id": info.PublicTaskID},
	}, nil
}

// FetchTask 查询任务。
//
// 先打 {id}/status 拿状态；完成后再打 {id} 取视频地址。两段式查询无法合并：
// status 在未完成时返回 202 且不含结果，结果地址在未完成时返回的是进度体。
func (a *TaskAdaptor) FetchTask(baseURL, key string, task *model.Task, proxy string) (*http.Response, error) {
	if task == nil {
		return nil, errors.New("missing Qiniu task")
	}
	taskID := task.GetUpstreamTaskID()
	if !isQueuePathSegment(taskID) {
		return nil, errors.New("invalid Qiniu task_id")
	}

	modelName := queryModelPath(task.Properties.UpstreamModelName)
	if !isQueuePathSegment(modelName) {
		// 轮询上下文缺失模型名时无法拼出队列路径，这是配置问题而非瞬时错误。
		return nil, errors.New("a valid upstream model name is required to build a Qiniu queue URL")
	}

	root := strings.TrimRight(baseURL, "/") + queuePathPrefix + url.PathEscape(modelName) + requestsPathSegment + url.PathEscape(taskID)

	client, err := service.GetHttpClientWithProxy(proxy)
	if err != nil {
		return nil, fmt.Errorf("new proxy http client failed: %w", err)
	}

	statusResp, err := doGet(client, root+statusPathSuffix, key)
	if err != nil {
		return nil, err
	}

	// 202 表示仍在队列或执行中，直接把进度响应交给 ParseTaskResult。
	if statusResp.StatusCode == http.StatusAccepted || statusResp.StatusCode/100 != 2 {
		return statusResp, nil
	}

	statusBody, err := io.ReadAll(statusResp.Body)
	_ = statusResp.Body.Close()
	if err != nil {
		return nil, err
	}

	var parsed statusResponse
	if err := common.Unmarshal(statusBody, &parsed); err != nil {
		return rebuildResponse(statusResp, statusBody), nil
	}

	// 非完成态（含 FAILED/ERROR）沿用状态体，由 ParseTaskResult 判定。
	if !strings.EqualFold(parsed.Status, statusCompleted) {
		return rebuildResponse(statusResp, statusBody), nil
	}

	// 完成后取结果体，里面有 url 与真实 duration（计费纠偏依赖后者）。
	resultResp, err := doGet(client, root, key)
	if err != nil {
		return nil, err
	}
	// The queue confirmed completion. A missing result object on the second
	// request must not be interpreted as a missing task and refunded immediately.
	if resultResp.StatusCode == http.StatusNotFound || resultResp.StatusCode == http.StatusGone {
		_ = resultResp.Body.Close()
		return rebuildResponse(statusResp, statusBody), nil
	}
	return resultResp, nil
}

func doGet(client *http.Client, url, key string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", key)
	req.Header.Set("Accept", "application/json")
	return client.Do(req)
}

// rebuildResponse 把已读完的 body 塞回响应，供上层继续读取。
func rebuildResponse(resp *http.Response, body []byte) *http.Response {
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp
}

// ParseTaskResult 解析状态体或结果体。
//
// 两种形状都可能到达：未完成时是 {status,queue_position}，完成时是 {video:{...}}。
// 以 video.url 是否存在作为首要判据，再回落到 status 字段。
func (a *TaskAdaptor) ParseTaskResult(_ *model.Task, _ *http.Response, respBody []byte) (*relaycommon.TaskInfo, error) {
	taskResult := relaycommon.TaskInfo{Code: 0}

	// 结果体优先：拿到 url 即可判定成功，无需再看 status。
	var result resultResponse
	if err := common.Unmarshal(respBody, &result); err == nil && result.Video != nil && result.Video.URL != "" {
		taskResult.Status = model.TaskStatusSuccess
		taskResult.Url = result.Video.URL
		taskResult.Progress = "100%"
		return &taskResult, nil
	}

	var status statusResponse
	if err := common.Unmarshal(respBody, &status); err != nil {
		return nil, fmt.Errorf("unmarshal task result failed: %w", err)
	}

	switch strings.ToUpper(strings.TrimSpace(status.Status)) {
	case statusInQueue:
		taskResult.Status = model.TaskStatusQueued
	case statusInProgress:
		taskResult.Status = model.TaskStatusInProgress
	case statusCompleted:
		// 状态称完成但结果里没有 url：按进行中处理，等下一轮取结果体。
		// 置为 SUCCESS 会以空 url 终结任务，置为 FAILURE 会触发全额退款而上游已计费。
		taskResult.Status = model.TaskStatusInProgress
	case statusFailed, statusError:
		taskResult.Status = model.TaskStatusFailure
		taskResult.Reason = firstNonEmpty(extractErrorMessage(respBody), status.Detail, "task failed")
	default:
		// 状态字段缺失或未知：不留空状态。轮询对空状态会按错误路径处理并最终全额退款。
		taskResult.Status = model.TaskStatusInProgress
	}

	return &taskResult, nil
}
