package qiniuvideo

import (
	"errors"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
)

func (a *TaskAdaptor) EstimateBilling(c *gin.Context, info *relaycommon.RelayInfo) map[string]float64 {
	ratios, _ := a.EstimateBillingValidated(c, info)
	return ratios
}

// EstimateBillingValidated keeps the configured per-second price and group
// ratio. The duration and resolution/audio tier match the submitted payload.
func (a *TaskAdaptor) EstimateBillingValidated(c *gin.Context, info *relaycommon.RelayInfo) (map[string]float64, error) {
	if info == nil {
		return nil, errors.New("Qiniu video billing requires relay information")
	}
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return nil, err
	}
	seconds, err := parseRequestedDuration(&req)
	if err != nil {
		return nil, err
	}
	tier := resolveTier(resolveGenerateAudio(&req), resolveResolution(&req))
	return map[string]float64{
		"seconds": float64(snapDurationSeconds(seconds)),
		"tier":    tierRatio(info.UpstreamModelName, tier),
	}, nil
}

func (a *TaskAdaptor) AdjustBillingOnComplete(task *model.Task, result *relaycommon.TaskInfo) int {
	quota, _ := a.AdjustBillingOnCompleteChecked(task, result)
	return quota
}

// AdjustBillingOnCompleteChecked settles both new tasks and migrated rows
// using the frozen pre-consumed quota. A missing or unusable duration leaves
// the stored charge intact, and the worker handles failure refunds separately.
func (a *TaskAdaptor) AdjustBillingOnCompleteChecked(task *model.Task, _ *relaycommon.TaskInfo) (int, *common.QuotaClamp) {
	if task == nil || task.Status != model.TaskStatusSuccess || task.Quota <= 0 || task.PrivateData.BillingContext == nil {
		return 0, nil
	}
	billing := task.PrivateData.BillingContext
	if billing.PerCallBilling {
		return 0, nil
	}
	maxSeconds := supportedDurations[len(supportedDurations)-1]
	reservedSeconds := billing.OtherRatios["seconds"]
	if !(reservedSeconds >= 1 && reservedSeconds <= float64(maxSeconds)) {
		return 0, nil
	}

	var result resultResponse
	if err := common.Unmarshal(task.Data, &result); err != nil || result.Video == nil || result.Video.URL == "" {
		return 0, nil
	}
	actualSeconds := result.Video.Duration
	if actualSeconds <= 0 || actualSeconds > maxSeconds || float64(actualSeconds) == reservedSeconds {
		return 0, nil
	}
	return common.QuotaFromFloatChecked(float64(task.Quota) * float64(actualSeconds) / reservedSeconds)
}
