package model

import (
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	UsageReconciliationCacheSyncNotRequired = "not_required"
	UsageReconciliationCacheSyncPending     = "pending"
	UsageReconciliationCacheSyncApplied     = "applied"
	UsageReconciliationCacheSyncFailed      = "failed"
)

func usageReconciliationCacheSyncStatus() string {
	if common.RedisEnabled {
		return UsageReconciliationCacheSyncPending
	}
	return UsageReconciliationCacheSyncNotRequired
}

// GetPendingUsageReconciliations returns committed financial corrections whose
// Redis projection has not been confirmed. The receipt is the durable recovery
// queue; no money operation is repeated while the worker retries the cache
// projection.
func GetPendingUsageReconciliations(limit int) ([]UsageReconciliation, error) {
	if limit <= 0 || limit > 500 {
		return nil, errors.New("invalid reconciliation sync batch size")
	}
	var rows []UsageReconciliation
	err := DB.Where("cache_sync_status IN ?", []string{
		UsageReconciliationCacheSyncPending,
		UsageReconciliationCacheSyncFailed,
	}).Order("id asc").Limit(limit).Find(&rows).Error
	return rows, err
}

func markUsageReconciliationCacheSync(receipt *UsageReconciliation, status string, syncErr error) error {
	if receipt == nil || receipt.Id <= 0 {
		return errors.New("invalid reconciliation cache sync receipt")
	}
	now := int64(0)
	if status == UsageReconciliationCacheSyncApplied {
		now = time.Now().Unix()
	}
	message := ""
	if syncErr != nil {
		message = syncErr.Error()
	}
	updates := map[string]any{
		"cache_sync_status":   status,
		"cache_sync_attempts": receipt.CacheSyncAttempts,
		"cache_sync_error":    message,
	}
	if now > 0 {
		updates["cache_synced_at"] = now
	}
	if err := DB.Model(&UsageReconciliation{}).Where("id = ?", receipt.Id).Updates(updates).Error; err != nil {
		return err
	}
	receipt.CacheSyncStatus = status
	receipt.CacheSyncError = message
	if now > 0 {
		receipt.CacheSyncedAt = now
	}
	return nil
}

// prepareUsageReconciliationCache fences live quota readers and removes
// cache snapshots before the SQL correction begins. A failed transaction can
// safely release the fences because the cache was only invalidated; it was not
// mutated to a new balance.
func prepareUsageReconciliationCache(receipt *UsageReconciliation) error {
	if receipt == nil || !common.RedisEnabled {
		return nil
	}
	if err := setUserQuotaCacheFence(receipt.UserId); err != nil {
		return err
	}
	if err := invalidateUserCache(receipt.UserId); err != nil {
		return err
	}
	if receipt.TokenKey != "" {
		if err := invalidateTokenCacheForMutation(receipt.TokenKey); err != nil {
			return err
		}
	}
	if receipt.TokenDeptId > 0 {
		if err := cacheDeleteTokenDept(receipt.TokenDeptId); err != nil {
			return err
		}
	}
	return nil
}

func releaseUsageReconciliationCacheFence(receipt *UsageReconciliation) error {
	if receipt == nil || !common.RedisEnabled {
		return nil
	}
	var firstErr error
	if err := clearUserQuotaCacheFence(receipt.UserId); err != nil {
		firstErr = err
	}
	if receipt.TokenKey != "" {
		if err := clearTokenCacheMutationFence(receipt.TokenKey); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// SyncUsageReconciliationCache projects one already-committed correction into
// Redis. It only invalidates/rebuilds cache state; the SQL receipt and balances
// remain the single financial operation. Retrying this function is idempotent.
func SyncUsageReconciliationCache(receipt *UsageReconciliation) error {
	if receipt == nil || receipt.Id <= 0 {
		return errors.New("invalid reconciliation cache sync receipt")
	}
	if !common.RedisEnabled {
		return markUsageReconciliationCacheSync(receipt, UsageReconciliationCacheSyncNotRequired, nil)
	}
	receipt.CacheSyncAttempts++
	if err := prepareUsageReconciliationCache(receipt); err != nil {
		_ = markUsageReconciliationCacheSync(receipt, UsageReconciliationCacheSyncFailed, err)
		return err
	}
	if err := markUsageReconciliationCacheSync(receipt, UsageReconciliationCacheSyncApplied, nil); err != nil {
		return fmt.Errorf("cache projection committed but receipt status update failed: %w", err)
	}
	if err := releaseUsageReconciliationCacheFence(receipt); err != nil {
		return fmt.Errorf("cache projection applied but fence release failed: %w", err)
	}
	return nil
}
