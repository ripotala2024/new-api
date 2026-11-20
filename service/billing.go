package service

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

const (
	BillingSourceWallet       = "wallet"
	BillingSourceSubscription = "subscription"
)

// PreConsumeBilling 根据用户计费偏好创建 BillingSession 并执行预扣费。
// 会话存储在 relayInfo.Billing 上，供后续 Settle / Refund 使用。
func PreConsumeBilling(c *gin.Context, preConsumedQuota int, relayInfo *relaycommon.RelayInfo) *types.NewAPIError {
	session, apiErr := NewBillingSession(c, relayInfo, preConsumedQuota)
	if apiErr != nil {
		return apiErr
	}
	relayInfo.Billing = session
	return nil
}

// ---------------------------------------------------------------------------
// SettleBilling — 后结算辅助函数
// ---------------------------------------------------------------------------

// SettleBilling 执行计费结算。如果 RelayInfo 上有 BillingSession 则通过 session 结算，
// 否则回退到旧的 PostConsumeQuota 路径（兼容按次计费等场景）。
func SettleBilling(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, actualQuota int) error {
	if relayInfo.Billing != nil {
		preConsumed := relayInfo.Billing.GetPreConsumedQuota()
		delta := actualQuota - preConsumed

		if delta > 0 {
			logger.LogInfo(ctx, fmt.Sprintf("预扣费后补扣费：%s（实际消耗：%s，预扣费：%s）",
				logger.FormatQuota(delta),
				logger.FormatQuota(actualQuota),
				logger.FormatQuota(preConsumed),
			))
		} else if delta < 0 {
			logger.LogInfo(ctx, fmt.Sprintf("预扣费后返还扣费：%s（实际消耗：%s，预扣费：%s）",
				logger.FormatQuota(-delta),
				logger.FormatQuota(actualQuota),
				logger.FormatQuota(preConsumed),
			))
		} else {
			logger.LogInfo(ctx, fmt.Sprintf("预扣费与实际消耗一致，无需调整：%s（按次计费）",
				logger.FormatQuota(actualQuota),
			))
		}

		if err := relayInfo.Billing.Settle(actualQuota); err != nil {
			return err
		}

		// 发送额度通知（订阅计费使用订阅剩余额度）
		if actualQuota != 0 {
			if relayInfo.BillingSource == BillingSourceSubscription {
				checkAndSendSubscriptionQuotaNotify(relayInfo)
			} else {
				checkAndSendQuotaNotify(relayInfo, actualQuota-preConsumed, preConsumed)
			}
		}
		return nil
	}

	// 回退：无 BillingSession 时使用后结算路径（如免费模型、关闭预估 token 计费的后扣场景）
	quotaDelta := actualQuota - relayInfo.FinalPreConsumedQuota
	if quotaDelta == 0 {
		return nil
	}
	if relayInfo.DisableEstimateTokenBilling && relayInfo.BillingSource == "" && actualQuota > 0 {
		return settlePostOnlyBilling(relayInfo, actualQuota)
	}
	return postConsumeQuota(relayInfo, quotaDelta, relayInfo.FinalPreConsumedQuota, true, false)
}

// settlePostOnlyBilling 在跳过预扣费（关闭预估 token 计费）时按用户计费偏好执行后扣结算。
func settlePostOnlyBilling(relayInfo *relaycommon.RelayInfo, actualQuota int) error {
	pref := common.NormalizeBillingPreference(relayInfo.UserSetting.BillingPreference)

	trySubscription := func() (bool, error) {
		if strings.TrimSpace(relayInfo.RequestId) == "" {
			return false, errors.New("requestId is empty")
		}
		res, err := model.PreConsumeUserSubscription(relayInfo.RequestId, relayInfo.UserId, relayInfo.OriginModelName, 0, int64(actualQuota))
		if err != nil {
			return false, err
		}
		relayInfo.BillingSource = BillingSourceSubscription
		relayInfo.SubscriptionId = res.UserSubscriptionId
		relayInfo.SubscriptionPreConsumed = res.PreConsumed
		relayInfo.SubscriptionPostDelta = 0
		relayInfo.SubscriptionAmountTotal = res.AmountTotal
		relayInfo.SubscriptionAmountUsedAfterPreConsume = res.AmountUsedAfter
		if planInfo, planErr := model.GetSubscriptionPlanInfoByUserSubscriptionId(res.UserSubscriptionId); planErr == nil && planInfo != nil {
			relayInfo.SubscriptionPlanId = planInfo.PlanId
			relayInfo.SubscriptionPlanTitle = planInfo.PlanTitle
		}
		if !relayInfo.IsPlayground {
			if tokenErr := model.DecreaseTokenQuota(relayInfo.TokenId, relayInfo.TokenKey, actualQuota); tokenErr != nil {
				return true, tokenErr
			}
		}
		checkAndSendSubscriptionQuotaNotify(relayInfo)
		return true, nil
	}

	switch pref {
	case "wallet_only":
		return postConsumeQuota(relayInfo, actualQuota, 0, true, false)
	case "subscription_only":
		_, err := trySubscription()
		return err
	case "wallet_first":
		// 优先尝试钱包：仅在用户仍有可用钱包额度或无活跃订阅时走钱包，否则尝试订阅
		userQuota, err := model.GetUserQuota(relayInfo.UserId, false)
		if err == nil && userQuota >= actualQuota {
			return postConsumeQuota(relayInfo, actualQuota, 0, true, false)
		}
		hasSub, subErr := model.HasActiveUserSubscription(relayInfo.UserId)
		if subErr == nil && hasSub {
			if ok, subConsumeErr := trySubscription(); ok {
				return subConsumeErr
			}
		}
		return postConsumeQuota(relayInfo, actualQuota, 0, true, false)
	case "subscription_first":
		fallthrough
	default:
		hasSub, err := model.HasActiveUserSubscription(relayInfo.UserId)
		if err != nil {
			return err
		}
		if !hasSub {
			return postConsumeQuota(relayInfo, actualQuota, 0, true, false)
		}
		ok, subErr := trySubscription()
		if ok {
			return subErr
		}
		allowOverflow, overflowErr := model.UserActiveSubscriptionsAllowWalletOverflow(relayInfo.UserId)
		if overflowErr != nil {
			return overflowErr
		}
		if allowOverflow {
			return postConsumeQuota(relayInfo, actualQuota, 0, true, false)
		}
		return subErr
	}
}
