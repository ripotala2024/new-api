package service

import (
	"errors"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
)

type RetryParam struct {
	Ctx          *gin.Context
	TokenGroup   string
	ModelName    string
	RequestPath  string
	Retry        *int
	resetNextTry bool
	// UsedChannelIds tracks channels already tried in this request so retries
	// avoid re-selecting a just-failed channel. Request-scoped and independent
	// of group switching (auto group). nil is treated as empty.
	UsedChannelIds map[int]bool
	// TokenGroups 是令牌绑定的有序可用分组（不含默认分组）。TokenGroup!="auto" 且非空时启用手动多分组路由。
	// Request-scoped；独立于全局 auto 分组。
	TokenGroups []string
	// SmartRouteEnabled 智能路由开关，控制多分组令牌（len(TokenGroups)>1）的跨组行为。
	// true=组内优先级耗尽后切下一个支持该模型的候选组；false=锁定首个匹配组，组内耗尽即返回错误。
	SmartRouteEnabled bool
}

// MarkChannelUsed records a channel id as already tried in this request.
func (p *RetryParam) MarkChannelUsed(channelId int) {
	if p.UsedChannelIds == nil {
		p.UsedChannelIds = make(map[int]bool)
	}
	p.UsedChannelIds[channelId] = true
}

func (p *RetryParam) GetRetry() int {
	if p.Retry == nil {
		return 0
	}
	return *p.Retry
}

func (p *RetryParam) SetRetry(retry int) {
	p.Retry = &retry
}

func (p *RetryParam) IncreaseRetry() {
	if p.resetNextTry {
		p.resetNextTry = false
		return
	}
	if p.Retry == nil {
		p.Retry = new(int)
	}
	*p.Retry++
}

func (p *RetryParam) ResetRetryNextTry() {
	p.resetNextTry = true
}

// buildTokenGroupCandidates 构造手动多分组路由的候选队列：
// 保序去重 tokenGroups，再与用户可用分组取交集。
// 顺序即优先级，由用户拖拽决定。此处不拼接默认分组 Group —— 写侧
// NormalizeGroups 已保证 Groups[0] == Group，Group 天然在首位。
// 越权分组被静默剔除。
func buildTokenGroupCandidates(tokenGroups []string, userGroup string, userTag string) []string {
	usable := GetUserUsableGroups(userGroup, userTag)
	seen := make(map[string]bool, len(tokenGroups))
	result := make([]string, 0, len(tokenGroups))
	for _, g := range tokenGroups {
		if g == "" || seen[g] {
			continue
		}
		seen[g] = true
		if _, ok := usable[g]; ok {
			result = append(result, g)
		}
	}
	return result
}

// CacheGetRandomSatisfiedChannel tries to get a random channel that satisfies the requirements.
// 尝试获取一个满足要求的随机渠道。
//
// For "auto" tokenGroup with cross-group Retry enabled:
// 对于启用了跨分组重试的 "auto" tokenGroup：
//
//   - Each group will exhaust all its priorities before moving to the next group.
//     每个分组会用完所有优先级后才会切换到下一个分组。
//
//   - Uses ContextKeyAutoGroupIndex to track current group index.
//     使用 ContextKeyAutoGroupIndex 跟踪当前分组索引。
//
//   - Uses ContextKeyAutoGroupRetryIndex to track the global Retry count when current group started.
//     使用 ContextKeyAutoGroupRetryIndex 跟踪当前分组开始时的全局重试次数。
//
//   - priorityRetry = Retry - startRetryIndex, represents the priority level within current group.
//     priorityRetry = Retry - startRetryIndex，表示当前分组内的优先级级别。
//
//   - When GetRandomSatisfiedChannel returns nil (priorities exhausted), moves to next group.
//     当 GetRandomSatisfiedChannel 返回 nil（优先级用完）时，切换到下一个分组。
//
// Example flow (2 groups, each with 2 priorities, RetryTimes=3):
// 示例流程（2个分组，每个有2个优先级，RetryTimes=3）：
//
//	Retry=0: GroupA, priority0 (startRetryIndex=0, priorityRetry=0)
//	         分组A, 优先级0
//
//	Retry=1: GroupA, priority1 (startRetryIndex=0, priorityRetry=1)
//	         分组A, 优先级1
//
//	Retry=2: GroupA exhausted → GroupB, priority0 (startRetryIndex=2, priorityRetry=0)
//	         分组A用完 → 分组B, 优先级0
//
//	Retry=3: GroupB, priority1 (startRetryIndex=2, priorityRetry=1)
//	         分组B, 优先级1
func CacheGetRandomSatisfiedChannel(param *RetryParam) (*model.Channel, string, error) {
	var channel *model.Channel
	var err error
	selectGroup := param.TokenGroup
	userGroup := common.GetContextKeyString(param.Ctx, constant.ContextKeyUserGroup)

	if param.TokenGroup != "auto" && len(param.TokenGroups) > 0 {
		userTag := common.GetContextKeyString(param.Ctx, constant.ContextKeyUserTag)
		candidates := buildTokenGroupCandidates(param.TokenGroups, userGroup, userTag)
		if len(candidates) == 0 {
			return nil, selectGroup, errors.New("no usable group for token multi-group routing")
		}

		startGroupIndex := 0
		if lastGroupIndex, exists := common.GetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex); exists {
			if idx, ok := lastGroupIndex.(int); ok {
				startGroupIndex = idx
			}
		}

		for i := startGroupIndex; i < len(candidates); i++ {
			group := candidates[i]
			priorityRetry := param.GetRetry()
			if i > startGroupIndex {
				priorityRetry = 0
			}
			channel, _ = model.GetRandomSatisfiedChannel(group, param.ModelName, priorityRetry, param.RequestPath, param.UsedChannelIds)
			if channel == nil {
				// 选组阶段：当前组无该模型可用渠道 → 跳下一组（开关两态均执行）
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i+1)
				param.SetRetry(0)
				continue
			}
			common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroup, group)
			selectGroup = group

			if param.SmartRouteEnabled {
				// 开：组内优先级耗尽 → 准备切下一组
				if priorityRetry >= common.RetryTimes {
					common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i+1)
					param.SetRetry(0)
					param.ResetRetryNextTry()
				} else {
					common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i)
				}
			} else {
				// 关：锁定当前组，不切组；外层 retryLoop 耗尽后返回该组的错误
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i)
			}
			break
		}
		// for 循环走完仍无渠道:候选组全部无该模型可用渠道 → 报错,不回退默认分组(契约2)
		if channel == nil {
			return nil, selectGroup, errors.New("no available channel in any token group for the model")
		}
	} else if param.TokenGroup == "auto" {
		if len(setting.GetAutoGroups()) == 0 {
			return nil, selectGroup, errors.New("auto groups is not enabled")
		}
		userTag := common.GetContextKeyString(param.Ctx, constant.ContextKeyUserTag)
		autoGroups := GetUserAutoGroup(userGroup, userTag)

		// startGroupIndex: the group index to start searching from
		// startGroupIndex: 开始搜索的分组索引
		startGroupIndex := 0
		crossGroupRetry := common.GetContextKeyBool(param.Ctx, constant.ContextKeyTokenCrossGroupRetry)

		if lastGroupIndex, exists := common.GetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex); exists {
			if idx, ok := lastGroupIndex.(int); ok {
				startGroupIndex = idx
			}
		}

		for i := startGroupIndex; i < len(autoGroups); i++ {
			autoGroup := autoGroups[i]
			// Calculate priorityRetry for current group
			// 计算当前分组的 priorityRetry
			priorityRetry := param.GetRetry()
			// If moved to a new group, reset priorityRetry and update startRetryIndex
			// 如果切换到新分组，重置 priorityRetry 并更新 startRetryIndex
			if i > startGroupIndex {
				priorityRetry = 0
			}
			logger.LogDebug(param.Ctx, "Auto selecting group: %s, priorityRetry: %d", autoGroup, priorityRetry)

			channel, _ = model.GetRandomSatisfiedChannel(autoGroup, param.ModelName, priorityRetry, param.RequestPath, param.UsedChannelIds)
			if channel == nil {
				// Current group has no available channel for this model, try next group
				// 当前分组没有该模型的可用渠道，尝试下一个分组
				logger.LogDebug(param.Ctx, "No available channel in group %s for model %s at priorityRetry %d, trying next group", autoGroup, param.ModelName, priorityRetry)
				// 重置状态以尝试下一个分组
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i+1)
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupRetryIndex, 0)
				// Reset retry counter so outer loop can continue for next group
				// 重置重试计数器，以便外层循环可以为下一个分组继续
				param.SetRetry(0)
				continue
			}
			common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroup, autoGroup)
			selectGroup = autoGroup
			logger.LogDebug(param.Ctx, "Auto selected group: %s", autoGroup)

			// Prepare state for next retry
			// 为下一次重试准备状态
			if crossGroupRetry && priorityRetry >= common.RetryTimes {
				// Current group has exhausted all retries, prepare to switch to next group
				// This request still uses current group, but next retry will use next group
				// 当前分组已用完所有重试次数，准备切换到下一个分组
				// 本次请求仍使用当前分组，但下次重试将使用下一个分组
				logger.LogDebug(param.Ctx, "Current group %s retries exhausted (priorityRetry=%d >= RetryTimes=%d), preparing switch to next group for next retry", autoGroup, priorityRetry, common.RetryTimes)
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i+1)
				// Reset retry counter so outer loop can continue for next group
				// 重置重试计数器，以便外层循环可以为下一个分组继续
				param.SetRetry(0)
				param.ResetRetryNextTry()
			} else {
				// Stay in current group, save current state
				// 保持在当前分组，保存当前状态
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i)
			}
			break
		}
	} else {
		channel, err = model.GetRandomSatisfiedChannel(param.TokenGroup, param.ModelName, param.GetRetry(), param.RequestPath, param.UsedChannelIds)
		if err != nil {
			return nil, param.TokenGroup, err
		}
	}
	return channel, selectGroup, nil
}
