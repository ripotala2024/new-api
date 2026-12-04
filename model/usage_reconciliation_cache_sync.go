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
	var firstErr error
	recordErr := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}

	// Remove the user hash so a subsequent admission reads the committed SQL
	// balance. A missing cache is safe: it is hydrated from the database.
	recordErr(invalidateUserCache(receipt.UserId))

	// The token key is captured in the receipt before the financial transaction
	// commits, so recovery still works if an administrator deletes the token
	// before the background worker runs.
	if receipt.TokenKey != "" {
		recordErr(invalidateTokenCacheForMutation(receipt.TokenKey))
	} else {
		var token Token
		err := DB.Select("id", commonKeyCol, "dept_id").
			Where("id = ? AND user_id = ?", receipt.TokenId, receipt.UserId).
			First(&token).Error
		if err == nil {
			receipt.TokenKey, receipt.TokenDeptId = token.Key, token.DeptId
			recordErr(invalidateTokenCacheForMutation(token.Key))
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			recordErr(err)
		}
	}

	if receipt.TokenDeptId > 0 {
		recordErr(cacheDeleteTokenDept(receipt.TokenDeptId))
	}

	if firstErr != nil {
		_ = markUsageReconciliationCacheSync(receipt, UsageReconciliationCacheSyncFailed, firstErr)
		return firstErr
	}
	if err := markUsageReconciliationCacheSync(receipt, UsageReconciliationCacheSyncApplied, nil); err != nil {
		return fmt.Errorf("cache projection committed but receipt status update failed: %w", err)
	}
	return nil
}
