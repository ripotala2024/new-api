package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// The native protocol and settlement are being integrated incrementally.
// Remove this release gate only when the channel verification, multi-model
// reconciliation and both UI/analytics acceptance gates in the design pass.
// This is deliberately not an environment variable or a user setting.
const claudeAdvisorReleaseReady = false

// CheckClaudeAdvisorAdmission runs before routing interception and pricing.
// Unrelated function tools and ordinary requests retain their existing path.
func CheckClaudeAdvisorAdmission(c *gin.Context, request *dto.ClaudeRequest) error {
	tools, err := dto.ClaudeAdvisorTools(request.Tools)
	if err != nil || len(tools) == 0 { return err }
	if !claudeAdvisorReleaseReady { return dto.ErrClaudeAdvisorBillingNotReady }
	if len(tools) != 1 { return errors.New("exactly one native Advisor tool is supported") }
	if common.GetContextKeyBool(c, constant.ContextKeyTokenModelLimitEnabled) {
		value, _ := common.GetContextKey(c, constant.ContextKeyTokenModelLimit)
		allowed, _ := value.(map[string]bool)
		for _, name := range []string{request.Model, tools[0].Model} {
			if _, ok := allowed[ratio_setting.FormatMatchingModelName(name)]; !ok {
				return errors.New("token is not authorized for the executor or Advisor model")
			}
		}
	}
	return nil
}

func advisorMap(c *gin.Context) (map[string]string, error) {
	mapping := map[string]string{}
	raw := c.GetString("model_mapping")
	if strings.TrimSpace(raw) == "" { return mapping, nil }
	if err := common.Unmarshal([]byte(raw), &mapping); err != nil {
		return nil, errors.New("invalid channel model mapping")
	}
	return mapping, nil
}

func advisorMappedModel(name string, mapping map[string]string) (string, error) {
	seen := map[string]bool{name: true}
	for {
		next := mapping[name]
		if next == "" || next == name { return name, nil }
		if seen[next] { return "", errors.New("advisor model_mapping_contains_cycle") }
		seen[next], name = true, next
	}
}

// The fingerprint binds an attestation to the selected native route, its
// key identity and effective settings, not just the channel ID. A later
// validation workflow must use this same function when recording evidence.
func ClaudeAdvisorCapabilityFingerprint(c *gin.Context, cap dto.ClaudeAdvisorCapability) (string, error) {
	settings, _ := common.GetContextKeyType[dto.ChannelSettings](c, constant.ContextKeyChannelSetting)
	settings.AdvisorBilling = nil
	other, _ := common.GetContextKeyType[dto.ChannelOtherSettings](c, constant.ContextKeyChannelOtherSetting)
	cap.VerifiedAt, cap.EvidenceRef, cap.Fingerprint = 0, "", ""
	record := map[string]any{
		"channel_id": common.GetContextKeyInt(c, constant.ContextKeyChannelId),
		"channel_type": common.GetContextKeyInt(c, constant.ContextKeyChannelType),
		"base_url": common.GetContextKeyString(c, constant.ContextKeyChannelBaseUrl),
		"key_fingerprint": common.Sha256([]byte(common.GetContextKeyString(c, constant.ContextKeyChannelKey))),
		"model_mapping": c.GetString("model_mapping"),
		"param_override": common.GetContextKeyStringMap(c, constant.ContextKeyChannelParamOverride),
		"header_override": common.GetContextKeyStringMap(c, constant.ContextKeyChannelHeaderOverride),
		"channel_settings": settings, "other_settings": other,
		"global_passthrough": model_setting.GetGlobalSettings().PassThroughRequestEnabled,
		"capability": cap,
	}
	raw, err := common.Marshal(record)
	if err != nil { return "", err }
	return common.Sha256(raw), nil
}

func validateAdvisorCapability(cap dto.ClaudeAdvisorCapability) error {
	if cap.ExecutorModel == "" || cap.AdvisorModel == "" || cap.MaxUses <= 0 || cap.MaxUses > 32 ||
		cap.MaxInputTokens <= 0 || cap.MaxInputTokens > 1_000_000_000 ||
		cap.MaxOutputTokens < 1024 || cap.MaxOutputTokens > 1_000_000_000 || cap.ExpressionReserveQuota < 0 ||
		cap.VerifiedAt <= 0 || cap.VerifiedAt > time.Now().Unix() || cap.EvidenceRef == "" || cap.Fingerprint == "" {
		return errors.New("Advisor capability has no valid verification or bounded usage")
	}
	if len(cap.ServedModels) > 32 { return errors.New("too many Advisor response model aliases") }
	for _, name := range cap.ServedModels {
		if name == "" || strings.TrimSpace(name) != name || len(name) > 256 {
			return errors.New("invalid verified Advisor response model alias")
		}
	}
	return nil
}

func currentAdvisorCapability(c *gin.Context, executor, advisor string) (dto.ClaudeAdvisorCapability, error) {
	if common.GetContextKeyInt(c, constant.ContextKeyChannelType) != constant.ChannelTypeAnthropic {
		return dto.ClaudeAdvisorCapability{}, errors.New("Advisor requires a validated native Anthropic channel")
	}
	settings, _ := common.GetContextKeyType[dto.ChannelSettings](c, constant.ContextKeyChannelSetting)
	policy := settings.AdvisorBilling
	if policy == nil || !policy.Enabled {
		return dto.ClaudeAdvisorCapability{}, errors.New("Advisor is disabled on this channel")
	}
	for _, cap := range policy.Capabilities {
		if cap.ExecutorModel != executor || cap.AdvisorModel != advisor { continue }
		if err := validateAdvisorCapability(cap); err != nil { return cap, err }
		fingerprint, err := ClaudeAdvisorCapabilityFingerprint(c, cap)
		if err != nil || fingerprint != cap.Fingerprint {
			return cap, errors.New("Advisor channel verification is stale; revalidation required")
		}
		return cap, nil
	}
	return dto.ClaudeAdvisorCapability{}, errors.New("Advisor model pair is not verified on this channel")
}

// reserveClaudeAdvisorQuota prices the worst allowed input bucket and
// output at the most expensive dynamic tier, independently of the executor.
// ExpressionReserveQuota is an explicit validated risk reservation, not
// a mathematical proof of a global maximum for an arbitrary expression.
func reserveClaudeAdvisorQuota(snap ClaudeAdvisorPriceSnapshot, calls, input, output int64, expressionReserve int) (int, error) {
	if calls <= 0 || calls > 32 || input <= 0 || output < 1024 || input > 1_000_000_000 || output > 1_000_000_000 {
		return 0, errors.New("invalid Advisor reservation bounds")
	}
	p := snap.Price
	if !finiteNonnegative(p.GroupRatioInfo.GroupRatio) || !finiteNonnegative(snap.QuotaPerUnit) || snap.QuotaPerUnit == 0 {
		return 0, errors.New("invalid Advisor reservation price")
	}
	if snap.Tiered != nil {
		if expressionReserve <= 0 { return 0, errors.New("Advisor expression has no validated risk reservation") }
		return checkedAdvisorQuota(decimal.NewFromInt(int64(expressionReserve)).Mul(decimal.NewFromInt(calls)))
	}
	group := decimal.NewFromFloat(p.GroupRatioInfo.GroupRatio)
	var perCall decimal.Decimal
	if p.UsePrice {
		if !finiteNonnegative(p.ModelPrice) { return 0, errors.New("invalid Advisor fixed price") }
		perCall = decimal.NewFromFloat(p.ModelPrice).Mul(decimal.NewFromFloat(snap.QuotaPerUnit)).Mul(group)
	} else {
		inputFactor, outputFactor, cacheFactor := 1.0, 1.0, 1.0
		for _, tier := range snap.DynamicTiers {
			if !finiteNonnegative(tier.InputRatio) || !finiteNonnegative(tier.OutputRatio) {
				return 0, errors.New("invalid Advisor dynamic tier")
			}
			inputFactor, outputFactor = max(inputFactor, tier.InputRatio), max(outputFactor, tier.OutputRatio)
		}
		for _, r := range []float64{p.CacheRatio, p.CacheCreationRatio, p.CacheCreation5mRatio, p.CacheCreation1hRatio} {
			if !finiteNonnegative(r) { return 0, errors.New("invalid Advisor cache ratio") }
			cacheFactor = max(cacheFactor, r)
		}
		if !finiteNonnegative(p.ModelRatio) || !finiteNonnegative(p.CompletionRatio) {
			return 0, errors.New("invalid Advisor token ratio")
		}
		in := decimal.NewFromInt(input).Mul(decimal.NewFromFloat(cacheFactor)).Mul(decimal.NewFromFloat(inputFactor))
		out := decimal.NewFromInt(output).Mul(decimal.NewFromFloat(p.CompletionRatio)).Mul(decimal.NewFromFloat(outputFactor))
		perCall = in.Add(out).Mul(decimal.NewFromFloat(p.ModelRatio)).Mul(group)
	}
	for _, r := range p.OtherRatios {
		if !finiteNonnegative(r) { return 0, errors.New("invalid Advisor additional ratio") }
		perCall = perCall.Mul(decimal.NewFromFloat(r))
	}
	return checkedAdvisorQuota(perCall.Mul(decimal.NewFromInt(calls)).Ceil())
}

// PrepareClaudeAdvisorBilling freezes the customer price and validates the
// initially selected route before any reservation is made. The initial
// implementation pins this reservation to one channel and group; retry
// must not silently change the price/capability it was admitted against.
func PrepareClaudeAdvisorBilling(c *gin.Context, info *relaycommon.RelayInfo, request *dto.ClaudeRequest, estimate bool) (*ClaudeAdvisorBillingPlan, error) {
	tools, err := dto.ClaudeAdvisorTools(request.Tools)
	if err != nil || len(tools) == 0 { return nil, err }
	if err := CheckClaudeAdvisorAdmission(c, request); err != nil { return nil, err }
	if !estimate || info.IsPlayground || common.GetContextKeyString(c, constant.ContextKeyPreInterceptModel) != "" {
		return nil, errors.New("Advisor requires a bounded native billing session without identity interception")
	}
	// Top-level executor usage aggregates all passes. Non-linear executor
	// pricing cannot yet be proved equivalent to per-pass settlement.
	if info.TieredBillingSnapshot != nil || info.PriceData.DynamicPricing != nil {
		return nil, errors.New("Advisor executor pricing requires per-pass validation")
	}
	if info.PriceData.QuotaToPreConsume < 0 {
		return nil, errors.New("invalid executor reservation")
	}
	channelID := common.GetContextKeyInt(c, constant.ContextKeyChannelId)
	tool := tools[0]
	if !model.IsChannelEnabledForGroupModel(info.UsingGroup, tool.Model, channelID) {
		return nil, errors.New("Advisor billing model is not available on this channel for the active group")
	}
	mapping, err := advisorMap(c)
	if err != nil { return nil, err }
	executorWire, err := advisorMappedModel(info.OriginModelName, mapping)
	if err != nil { return nil, err }
	advisorWire, err := advisorMappedModel(tool.Model, mapping)
	if err != nil { return nil, err }
	cap, err := currentAdvisorCapability(c, executorWire, advisorWire)
	if err != nil { return nil, err }
	calls, output := cap.MaxUses, cap.MaxOutputTokens
	if tool.MaxUses != nil { calls = *tool.MaxUses }
	if tool.MaxTokens != nil { output = *tool.MaxTokens }
	if calls > cap.MaxUses || output > cap.MaxOutputTokens {
		return nil, errors.New("requested Advisor limits exceed verified capability")
	}
	settings, _ := common.GetContextKeyType[dto.ChannelSettings](c, constant.ContextKeyChannelSetting)
	if model_setting.GetGlobalSettings().PassThroughRequestEnabled || settings.PassThroughBodyEnabled {
		if tool.MaxUses == nil || tool.MaxTokens == nil || executorWire != info.OriginModelName || advisorWire != tool.Model {
			return nil, errors.New("Advisor passthrough requires explicit bounded limits and unmapped wire model names")
		}
	}
	snap, err := FreezeClaudeAdvisorPrice(tool.Model, advisorWire, info.PriceData.GroupRatioInfo, common.QuotaPerUnit)
	if err != nil { return nil, err }
	reserve, err := reserveClaudeAdvisorQuota(snap, calls, cap.MaxInputTokens, output, cap.ExpressionReserveQuota)
	if err != nil { return nil, err }
	total, err := checkedAdvisorQuota(decimal.NewFromInt(int64(info.PriceData.QuotaToPreConsume)).Add(decimal.NewFromInt(int64(reserve))))
	if err != nil { return nil, err }
	prices := map[string]ClaudeAdvisorPriceSnapshot{advisorWire: snap}
	for _, served := range cap.ServedModels {
		alias := snap
		alias.WireModel = served
		prices[served] = alias
	}
	plan := &ClaudeAdvisorBillingPlan{
		Prices: prices, RequestedModel: tool.Model, ReservedQuota: reserve,
		ChannelID: channelID, Group: info.UsingGroup, GroupRatio: info.PriceData.GroupRatioInfo.GroupRatio,
		AuthorizedCalls: calls, MaxInputTokens: cap.MaxInputTokens, MaxOutputTokens: output,
		ExecutorWireModel: executorWire, AdvisorWireModel: advisorWire,
		CapabilityFingerprint: cap.Fingerprint, TotalReservation: total,
	}
	info.ForcePreConsume = true
	setClaudeAdvisorPlan(c, plan)
	return plan, nil
}

// PrepareClaudeAdvisorAttempt is called after channel selection and top-level
// model mapping. It rechecks the reservation and capability, and maps only
// the native tool's model and missing bounded parameters on non-pass-through
// requests. The original request remains unchanged for retries.
func PrepareClaudeAdvisorAttempt(c *gin.Context, info *relaycommon.RelayInfo, request *dto.ClaudeRequest) error {
	plan := CurrentClaudeAdvisorPlan(c)
	if plan == nil { return dto.RejectClaudeAdvisorUntilBillingReady(request.Tools) }
	if !claudeAdvisorReleaseReady { return dto.ErrClaudeAdvisorBillingNotReady }
	if info.ChannelMeta == nil || info.ChannelType != constant.ChannelTypeAnthropic ||
		info.ChannelId != plan.ChannelID || info.UsingGroup != plan.Group ||
		info.PriceData.GroupRatioInfo.GroupRatio != plan.GroupRatio || info.IsEstimateTokenBillingDisabled() ||
		info.Billing == nil || info.Billing.GetPreConsumedQuota() < plan.TotalReservation ||
		info.UpstreamModelName != plan.ExecutorWireModel {
		return errors.New("Advisor route no longer matches the approved reservation")
	}
	cap, err := currentAdvisorCapability(c, plan.ExecutorWireModel, plan.AdvisorWireModel)
	if err != nil || cap.Fingerprint != plan.CapabilityFingerprint {
		return errors.New("Advisor channel verification changed after admission")
	}
	if !model.IsChannelEnabledForGroupModel(info.UsingGroup, plan.RequestedModel, info.ChannelId) {
		return errors.New("Advisor access changed after admission")
	}
	if model_setting.GetGlobalSettings().PassThroughRequestEnabled || info.ChannelSetting.PassThroughBodyEnabled {
		return nil
	}
	raw, err := common.Marshal(request.Tools)
	if err != nil { return err }
	mapping, err := advisorMap(c)
	if err != nil { return err }
	mapped, tools, err := dto.MapClaudeAdvisorToolModels(json.RawMessage(raw), mapping)
	if err != nil { return err }
	if len(tools) != 1 || tools[0].Model != plan.AdvisorWireModel {
		return errors.New("Advisor wire model no longer matches the approved reservation")
	}
	if tools[0].MaxUses == nil {
		mapped, err = sjson.SetBytes(mapped, fmt.Sprintf("%d.max_uses", tools[0].Index), plan.AuthorizedCalls)
		if err != nil { return err }
	}
	if tools[0].MaxTokens == nil {
		mapped, err = sjson.SetBytes(mapped, fmt.Sprintf("%d.max_tokens", tools[0].Index), plan.MaxOutputTokens)
		if err != nil { return err }
	}
	request.Tools = json.RawMessage(mapped)
	return nil
}

// ValidateClaudeAdvisorWire is the last check after conversion, field
// filtering and ParamOverride; an unexpected nested tool must not dispatch.
func ValidateClaudeAdvisorWire(c *gin.Context, body []byte) error {
	plan := CurrentClaudeAdvisorPlan(c)
	if plan == nil { return dto.RejectClaudeAdvisorWireUntilBillingReady(body) }
	if !claudeAdvisorReleaseReady { return dto.ErrClaudeAdvisorBillingNotReady }
	return validateAdmittedAdvisorWire(plan, body)
}

func validateAdmittedAdvisorWire(plan *ClaudeAdvisorBillingPlan, body []byte) error {
	if !gjson.ValidBytes(body) || gjson.GetBytes(body, "model").String() != plan.ExecutorWireModel {
		return errors.New("Advisor executor changed before dispatch")
	}
	raw := gjson.GetBytes(body, "tools")
	tools, err := dto.ClaudeAdvisorTools(json.RawMessage(raw.Raw))
	if err != nil { return err }
	if len(tools) != 1 || tools[0].Model != plan.AdvisorWireModel ||
		tools[0].MaxUses == nil || *tools[0].MaxUses != plan.AuthorizedCalls ||
		tools[0].MaxTokens == nil || *tools[0].MaxTokens != plan.MaxOutputTokens {
		return errors.New("Advisor tool or limits changed before dispatch")
	}
	return nil
}

// A typed request mutation is not sufficient to establish a native route.
func ClaudeAdvisorHasPlan(c *gin.Context) bool { return CurrentClaudeAdvisorPlan(c) != nil }
