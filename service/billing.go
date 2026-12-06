package service

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

const (
	BillingSourceWallet       = "wallet"
	BillingSourceSubscription = "subscription"
)

// PreConsumeBilling 根据用户计费偏好创建 BillingSession 并执行预扣费。
// 会话存储在 relayInfo.Billing 上，供后续 Settle / Refund 使用。
// 会话已存在时（任务重试换到另一个渠道）把预扣补到 preConsumedQuota，
// 和首次预扣一样必须由余额覆盖。
func PreConsumeBilling(c *gin.Context, preConsumedQuota int, relayInfo *relaycommon.RelayInfo) *types.NewAPIError {
	if relayInfo != nil && relayInfo.QuotaClamp != nil {
		return types.NewErrorWithStatusCode(
			relayInfo.QuotaClamp,
			types.ErrorCodeModelPriceError,
			http.StatusBadRequest,
			types.ErrOptionWithSkipRetry(),
		)
	}
	if preConsumedQuota < 0 {
		return types.NewErrorWithStatusCode(
			fmt.Errorf("pre-consume quota cannot be negative: %d", preConsumedQuota),
			types.ErrorCodeModelPriceError,
			http.StatusBadRequest,
			types.ErrOptionWithSkipRetry(),
		)
	}
	if relayInfo != nil && relayInfo.Billing != nil {
		if err := relayInfo.Billing.ReserveBeforeSubmit(preConsumedQuota); err != nil {
			var apiErr *types.NewAPIError
			if errors.As(err, &apiErr) {
				return apiErr
			}
			return types.NewErrorWithStatusCode(err, types.ErrorCodeInsufficientUserQuota, http.StatusForbidden, types.ErrOptionWithSkipRetry())
		}
		return nil
	}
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
			logger.LogInfo(ctx, common.LogText("charging the difference after pre-consume: %s (actual %s, pre-consumed %s)",
				logger.FormatQuota(delta),
				logger.FormatQuota(actualQuota),
				logger.FormatQuota(preConsumed),
			))
		} else if delta < 0 {
			logger.LogInfo(ctx, common.LogText("refunding the difference after pre-consume: %s (actual %s, pre-consumed %s)",
				logger.FormatQuota(-delta),
				logger.FormatQuota(actualQuota),
				logger.FormatQuota(preConsumed),
			))
		} else {
			logger.LogInfo(ctx, common.LogText("pre-consumed quota matches the actual quota, no adjustment: %s (per-request billing)",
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

	// 回退：无 BillingSession 时使用旧路径
	quotaDelta := actualQuota - relayInfo.FinalPreConsumedQuota
	if quotaDelta != 0 {
		return PostConsumeQuota(relayInfo, quotaDelta, relayInfo.FinalPreConsumedQuota, true)
	}
	return nil
}


// ValidateDeferredTokenBilling preserves pricing bounds and department
// admission checks even though estimated quota is not reserved.
func ValidateDeferredTokenBilling(info *relaycommon.RelayInfo, estimatedQuota int) *types.NewAPIError {
	if info == nil {
		return types.NewError(errors.New("relayInfo is nil"), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}
	if info.QuotaClamp != nil {
		return types.NewErrorWithStatusCode(info.QuotaClamp, types.ErrorCodeModelPriceError, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	if estimatedQuota < 0 || estimatedQuota > common.MaxQuota {
		return types.NewErrorWithStatusCode(errors.New("estimated quota out of range"), types.ErrorCodeModelPriceError, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	return checkTokenDeptQuota(info)
}

// settleTextBilling leaves department aggregation to PostTextConsumeQuota.
// Other callers keep the existing PostConsumeQuota contract.
func settleTextBilling(ctx *gin.Context, info *relaycommon.RelayInfo, actualQuota int) error {
	if info.Billing != nil {
		return SettleBilling(ctx, info, actualQuota)
	}
	if info.DeferredTokenReservation && info.FinalPreConsumedQuota == 0 && info.BillingSource == "" && actualQuota > 0 {
		return settlePostOnlyBilling(info, actualQuota)
	}
	delta := actualQuota - info.FinalPreConsumedQuota
	if delta == 0 {
		return nil
	}
	_, err := postConsumeQuotaWithDepartment(info, delta, info.FinalPreConsumedQuota, true, false)
	return err
}

func settlePostOnlyBilling(relayInfo *relaycommon.RelayInfo, actualQuota int) error {
	pref := common.NormalizeBillingPreference(relayInfo.UserSetting.BillingPreference)

	trySubscription := func() (bool, error) {
		if strings.TrimSpace(relayInfo.RequestId) == "" {
			return false, errors.New("requestId is empty")
		}
		res, err := model.PreConsumeUserSubscription(relayInfo.RequestId, relayInfo.UserId, relayInfo.GetBillingModelName(), 0, int64(actualQuota))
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
		return settlePostOnlyWallet(relayInfo, actualQuota)
	case "subscription_only":
		_, err := trySubscription()
		return err
	case "wallet_first":
		// 优先尝试钱包：仅在用户仍有可用钱包额度或无活跃订阅时走钱包，否则尝试订阅
		userQuota, err := model.GetUserQuota(relayInfo.UserId, false)
		if err == nil && userQuota >= actualQuota {
			return settlePostOnlyWallet(relayInfo, actualQuota)
		}
		hasSub, subErr := model.HasActiveUserSubscription(relayInfo.UserId)
		if subErr == nil && hasSub {
			if ok, subConsumeErr := trySubscription(); ok {
				return subConsumeErr
			}
		}
		return settlePostOnlyWallet(relayInfo, actualQuota)
	case "subscription_first":
		fallthrough
	default:
		hasSub, err := model.HasActiveUserSubscription(relayInfo.UserId)
		if err != nil {
			return err
		}
		if !hasSub {
			return settlePostOnlyWallet(relayInfo, actualQuota)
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
			return settlePostOnlyWallet(relayInfo, actualQuota)
		}
		return subErr
	}
}

func settlePostOnlyWallet(info *relaycommon.RelayInfo, actualQuota int) error {
	info.BillingSource = BillingSourceWallet
	_, err := postConsumeQuotaWithDepartment(info, actualQuota, 0, true, false)
	return err
}
