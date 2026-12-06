package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"gorm.io/gorm"
)

// ResolveConsumeUsageLookup checks ownership before trying one extra hop for an abnormal stream.
func ResolveConsumeUsageLookup(ctx context.Context, requestID string, tokenID int, allowUpstream bool) (*model.UpstreamUsageLookup, error) {
	if tokenID <= 0 || requestID == "" {
		return nil, model.ErrUsageLookupNotFound
	}
	if ctx == nil { ctx = context.Background() }
	entry, err := model.FindConsumeLogForUsageLookup(ctx, requestID, tokenID)
	if err != nil {
		return nil, err
	}
	local, localErr := entry.UsageForLookup()
	if allowUpstream && local != nil && !local.UsageRecoveredFromUpstream && local.StreamStatus != nil && local.StreamStatus.Status == "error" &&
		entry.SourceId == 0 && entry.UpstreamRequestId != "" {
		if recovered := recoverAbnormalLookup(ctx, entry, local); recovered != nil {
			return recovered, nil
		}
	}
	if localErr != nil {
		return nil, localErr
	}
	return local, nil
}

func recoverAbnormalLookup(ctx context.Context, entry *model.Log, local *model.UpstreamUsageLookup) *model.UpstreamUsageLookup {
	var other map[string]any
	if common.UnmarshalJsonStr(entry.Other, &other) != nil {
		return nil
	}
	channel, err := model.GetChannelById(entry.ChannelId, true)
	if err != nil || channel.GetBaseURL() == "" {
		return nil
	}
	key, err := reconciliationChannelKey(channel, other)
	if err != nil {
		return nil
	}
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
		ChannelBaseUrl: channel.GetBaseURL(), ApiKey: key, ChannelSetting: channel.GetSetting(),
	}}
	hopCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	recovered, err := fetchUpstreamUsage(hopCtx, info, entry.UpstreamRequestId, true)
	if err != nil || !usableUpstreamUsage(recovered) || recovered.LocalCountTokens ||
		recovered.UsageRecoveredFromUpstream || recovered.StreamStatus == nil || recovered.StreamStatus.Status != "ok" ||
		(local.UsageSemantic != "" && local.UsageSemantic != recovered.UsageSemantic) {
		return nil
	}
	// Ensure the legacy result can be represented before returning it as
	// recovered usage. A successful lookup is not proof that local money
	// has been corrected; the receipt below remains authoritative.
	probe := &dto.Usage{UsageSemantic: local.UsageSemantic}
	if !replaceRecoveredBillingUsage(nil, probe, recovered) {
		return nil
	}
	if err := model.RecordUsageLookupRecovery(ctx, entry, recovered); err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("could not save recovered usage for log %d: %v", entry.Id, err))
	}
	if err := applyDownstreamUsageRecovery(entry, other, local, recovered); err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("could not reconcile recovered usage for log %d: %v", entry.Id, err))
	}
	recovered.UsageRecoveredFromUpstream = true
	recovered.StreamStatus = local.StreamStatus
	return recovered
}

// applyDownstreamUsageRecovery adjusts the original bill only after its first settlement completed.
func applyDownstreamUsageRecovery(entry *model.Log, other map[string]any, local, recovered *upstreamUsageData) error {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return nil
	}
	admin, _ := other["admin_info"].(map[string]any)
	if admin["billing_settlement_status"] != "settled" || other["is_task"] == true {
		return errors.New("original log is not eligible for automatic reconciliation")
	}
	// An unsuccessful log projection is retried from its receipt. An existing manual receipt also wins.
	if receipt, err := model.GetUsageReconciliation(entry.RequestId); err == nil {
		return model.ProjectUsageReconciliation(receipt)
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	unique, err := model.GetLocalConsumeLogByRequestId(entry.RequestId)
	if err != nil {
		return err
	}
	if unique.Id != entry.Id || unique.TokenId != entry.TokenId || unique.UserId != entry.UserId || unique.Quota != entry.Quota {
		return model.ErrUsageReconciliationConflict
	}
	usage := &dto.Usage{UsageSemantic: local.UsageSemantic}
	if !replaceRecoveredBillingUsage(nil, usage, recovered) {
		return errors.New("recovered usage cannot be represented by the historical billing contract")
	}
	const operatorID = 0 // Automatic adjustment has no administrator actor.
	backfill := map[string]any{
		"status": "success", "source": model.UsageBackfillSourceDownstreamLookup,
		"reason": "usage_recovered_from_upstream", "usage_recovered_from_upstream": true,
		"upstream_stream_status": recovered.StreamStatus.Status, "checked_at": time.Now().Unix(),
	}
	corrected, err := buildReconciledUsageLog(entry, other, usage, backfill, false, operatorID)
	if err != nil {
		return err
	}
	if !local.LocalCountTokens && corrected.Quota == entry.Quota && sameUpstreamTokenUsage(local, recovered) {
		return nil
	}
	receipt, _, err := model.ApplyUsageReconciliation(entry, corrected, operatorID)
	if err != nil {
		return err
	}
	return model.ProjectUsageReconciliation(receipt)
}

func sameUpstreamTokenUsage(a, b *upstreamUsageData) bool {
	first, second := *a, *b
	first.StreamStatus, second.StreamStatus = nil, nil
	return first == second
}
