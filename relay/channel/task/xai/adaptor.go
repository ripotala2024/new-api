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

	var meta struct {
		Resolution    string `json:"resolution"`
		AspectRatio   string `json:"aspect_ratio"`
		GenerateAudio *bool  `json:"generate_audio"`
		User          string `json:"user"`
	}
	if err := taskcommon.UnmarshalMetadata(req.Metadata, &meta); err != nil {
		return nil, errors.Wrap(err, "invalid_metadata")
	}

	// resolution / aspect_ratio 优先用客户端显式指定的 metadata 值，未指定时从 req.Size 推导。
	payload.Resolution = taskcommon.DefaultString(meta.Resolution, SizeToResolution(req.Size))
	payload.AspectRatio = taskcommon.DefaultString(meta.AspectRatio, ResolveAspectRatio(req.Size))
	payload.Duration = ResolveDuration(req)
	payload.GenerateAudio = meta.GenerateAudio
	payload.User = meta.User
	payload.Image = ExtractImageRef(req)

	return payload, nil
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
		taskErr = service.TaskErrorWrapper(fmt.Errorf("request_id is empty"), "invalid_response", http.StatusInternalServerError)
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
		taskResult.Reason = "task failed"
	case "expired":
		taskResult.Status = model.TaskStatusFailure
		taskResult.Reason = "task expired"
	}

	if resp.Progress > 0 && resp.Progress < 100 {
		taskResult.Progress = fmt.Sprintf("%d%%", resp.Progress)
	}

	return &taskResult, nil
}

func (a *TaskAdaptor) GetModelList() []string {
	return ModelList
}

func (a *TaskAdaptor) GetChannelName() string {
	return ChannelName
}
