package model

import (
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// UsageReconciliation is a durable receipt for one financial correction. The unique
// request ID and quota changes commit in the same main-database transaction.
// A separate log database is a retryable projection, never a second money operation.
type UsageReconciliation struct {
	Id           int    `json:"id" gorm:"primaryKey"`
	RequestId    string `json:"request_id" gorm:"type:varchar(64);uniqueIndex;not null"`
	OperationKey string `json:"-" gorm:"type:varchar(64);default:''"`
	LogId        int    `json:"log_id"`
	UserId       int    `json:"user_id"`
	TokenId      int    `json:"token_id"`
	TokenKey      string `json:"-" gorm:"type:varchar(512);default:''"`
	TokenDeptId   int    `json:"token_dept_id" gorm:"default:0"`
	ChannelId    int    `json:"channel_id"`
	OperatorId   int    `json:"operator_id"`
	OldQuota     int    `json:"old_quota"`
	NewQuota     int    `json:"new_quota"`
	Delta        int    `json:"delta"`
	LogUpdated   bool   `json:"log_updated"`
	CreatedAt    int64  `json:"created_at"`
	OriginalLog  string `json:"-" gorm:"type:text;not null"`
	CorrectedLog string `json:"-" gorm:"type:text;not null"`
	// CacheSyncStatus records the durable post-commit cache projection. The
	// financial SQL transaction is authoritative; a pending status is retried
	// after a process crash instead of re-applying money.
	CacheSyncStatus   string `json:"cache_sync_status" gorm:"type:varchar(16);default:'not_required';index"`
	CacheSyncAttempts int    `json:"cache_sync_attempts" gorm:"default:0"`
	CacheSyncError    string `json:"cache_sync_error,omitempty" gorm:"type:text"`
	CacheSyncedAt     int64  `json:"cache_synced_at,omitempty"`
}

var ErrUsageReconciliationConflict = errors.New("usage reconciliation conflict")

func GetLocalConsumeLogByRequestId(requestId string) (*Log, error) {
	var rows []Log
	if err := LOG_DB.Where("request_id = ? AND type = ? AND source_id = ?", requestId, LogTypeConsume, 0).Limit(2).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	if len(rows) != 1 {
		return nil, fmt.Errorf("%w: multiple local consume logs", ErrUsageReconciliationConflict)
	}
	return &rows[0], nil
}

func GetRecentUsageBackfillFailures(start, end int64, afterId, limit int) ([]Log, error) {
	if limit < 1 || limit > 500 || start < 0 || end < start || end-start > 300 {
		return nil, errors.New("invalid failure query window or page size")
	}
	query := LOG_DB.Where("type = ? AND source_id = ? AND created_at >= ? AND created_at <= ? AND usage_backfill_status IN ?", LogTypeConsume, 0, start, end, []string{"failed", "skipped", "warning"})
	if afterId > 0 {
		query = query.Where("id > ?", afterId)
	}
	var logs []Log
	err := query.Order("id asc").Limit(limit).Find(&logs).Error
	return logs, err
}

func GetUsageReconciliation(requestId string) (*UsageReconciliation, error) {
	var receipt UsageReconciliation
	err := DB.Where("request_id = ?", requestId).First(&receipt).Error
	return &receipt, err
}

// ApplyUsageReconciliation adjusts user funding, token, department and channel
// totals atomically. It never increases request_count. Concurrent duplicates
// return the winning receipt without executing another adjustment.
func ApplyUsageReconciliation(original, corrected *Log, operatorId int) (*UsageReconciliation, bool, error) {
	if original == nil || corrected == nil || original.RequestId == "" ||
		original.RequestId != corrected.RequestId || original.Id <= 0 || original.Id != corrected.Id ||
		original.UserId <= 0 || original.UserId != corrected.UserId ||
		original.TokenId <= 0 || original.TokenId != corrected.TokenId ||
		original.ChannelId != corrected.ChannelId || original.SourceId != 0 || corrected.SourceId != 0 ||
		original.Type != LogTypeConsume || corrected.Type != LogTypeConsume ||
		original.Quota < 0 || corrected.Quota < 0 ||
		original.Quota > common.MaxQuota || corrected.Quota > common.MaxQuota {
		return nil, false, errors.New("invalid reconciliation")
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return nil, false, errors.New("usage reconciliation requires a transactional SQL log database")
	}
	before, err := common.Marshal(original)
	if err != nil {
		return nil, false, err
	}
	after, err := common.Marshal(corrected)
	if err != nil {
		return nil, false, err
	}
	receipt := &UsageReconciliation{RequestId: original.RequestId, LogId: original.Id, UserId: original.UserId,
		TokenId: original.TokenId, ChannelId: original.ChannelId, OperatorId: operatorId,
		OldQuota: original.Quota, NewQuota: corrected.Quota, Delta: corrected.Quota - original.Quota,
		CreatedAt: time.Now().Unix(), OriginalLog: string(before), CorrectedLog: string(after),
		CacheSyncStatus: usageReconciliationCacheSyncStatus()}
	nonce := common.GetUUID()
	receipt.OperationKey = nonce
	var other struct {
		BillingSource  string `json:"billing_source"`
		SubscriptionId int    `json:"subscription_id"`
		AdminInfo      struct {
			TokenDeptID *int `json:"token_dept_id"`
		} `json:"admin_info"`
	}
	if err := common.UnmarshalJsonStr(original.Other, &other); err != nil {
		return nil, false, err
	}
	cacheFencePrepared := false
	alreadyApplied := false
	var token Token
	var deptID int
	apply := func() error {
		return DB.Transaction(func(tx *gorm.DB) error {
		insert := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(receipt)
		if insert.Error != nil {
			return insert.Error
		}
		// MySQL clientFoundRows may report one affected row for a no-op upsert.
		// Compare the stored nonce instead of inferring ownership from RowsAffected.
		var stored UsageReconciliation
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("request_id = ?", original.RequestId).First(&stored).Error; err != nil {
			return err
		}
		*receipt = stored
		if stored.OperationKey != nonce {
			alreadyApplied = true
			return nil
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND user_id = ?", original.TokenId, original.UserId).First(&token).Error; err != nil {
			return err
		}
		if receipt.TokenKey == "" {
			receipt.TokenKey, receipt.TokenDeptId = token.Key, token.DeptId
			if err := tx.Model(receipt).Updates(map[string]any{"token_key": receipt.TokenKey, "token_dept_id": receipt.TokenDeptId}).Error; err != nil {
				return err
			}
		}
		if receipt.TokenKey != token.Key || receipt.TokenDeptId != token.DeptId {
			return fmt.Errorf("%w: token identity changed during reconciliation", ErrUsageReconciliationConflict)
		}
		if receipt.Delta != 0 && common.RedisEnabled {
			// Redis is a projection, not the financial boundary. If the cache is
			// unavailable (including during startup or a transient outage), keep
			// the SQL correction in the same transaction and persist the failed
			// projection for the retry worker. A successful fence still protects
			// the transaction from stale readers. When preparation fails halfway,
			// the fence is intentionally left to expire rather than released while
			// the cache state is unknown.
			if err := prepareUsageReconciliationCache(receipt); err != nil {
				receipt.CacheSyncAttempts++
				receipt.CacheSyncStatus = UsageReconciliationCacheSyncFailed
				receipt.CacheSyncError = err.Error()
			if updateErr := tx.Model(receipt).Updates(map[string]any{
					"cache_sync_status":   receipt.CacheSyncStatus,
					"cache_sync_attempts": receipt.CacheSyncAttempts,
					"cache_sync_error":    receipt.CacheSyncError,
				}).Error; updateErr != nil {
					return updateErr
				}
			} else {
				cacheFencePrepared = true
			}
		}
		delta := receipt.Delta
		if delta != 0 {
			snapshot := other.AdminInfo.TokenDeptID
			if snapshot == nil || *snapshot < 0 {
				return fmt.Errorf("%w: historical token department is unknown; audit required", ErrUsageReconciliationConflict)
			}
			// Department totals may have been rebuilt from current token membership.
			if *snapshot != token.DeptId {
				return fmt.Errorf("%w: token department changed; audit required", ErrUsageReconciliationConflict)
			}
			deptID = *snapshot
			userQuery := tx.Model(&User{}).Where("id = ?", original.UserId)
			updates := map[string]any{"used_quota": gorm.Expr("used_quota + ?", delta)}
			switch other.BillingSource {
			case "", "wallet":
				updates["quota"] = gorm.Expr("quota - ?", delta)
				if delta > 0 {
					userQuery = userQuery.Where("quota >= ?", delta)
				} else if delta < 0 {
					userQuery = userQuery.Where("quota <= ?", common.MaxWalletQuota+delta)
				}
			case "subscription":
				var sub UserSubscription
				if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND user_id = ?", other.SubscriptionId, original.UserId).First(&sub).Error; err != nil {
					return err
				}
				var consumed SubscriptionPreConsumeRecord
				if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("request_id = ? AND user_id = ? AND user_subscription_id = ?", original.RequestId, original.UserId, sub.Id).First(&consumed).Error; err != nil {
					return fmt.Errorf("%w: subscription preconsume record unavailable", ErrUsageReconciliationConflict)
				}
				if consumed.Status != "consumed" || consumed.CreatedAt < sub.LastResetTime || original.CreatedAt < sub.LastResetTime || sub.AmountUsed+int64(delta) < 0 || (delta > 0 && sub.AmountTotal > 0 && sub.AmountUsed+int64(delta) > sub.AmountTotal) {
					return fmt.Errorf("%w: subscription billing period or quota changed", ErrUsageReconciliationConflict)
				}
				if err := tx.Model(&sub).Update("amount_used", gorm.Expr("amount_used + ?", delta)).Error; err != nil {
					return err
				}
			default:
				return errors.New("unsupported billing source")
			}
			result := userQuery.Updates(updates)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return errors.New("user unavailable or insufficient wallet quota")
			}
			if delta > 0 && !token.UnlimitedQuota && token.RemainQuota < delta {
				return errors.New("insufficient token quota")
			}
			if err := tx.Model(&Token{}).Where("id = ?", token.Id).Updates(map[string]any{
				"remain_quota": gorm.Expr("remain_quota - ?", delta), "used_quota": gorm.Expr("used_quota + ?", delta),
			}).Error; err != nil {
				return err
			}
			result = tx.Model(&Channel{}).Where("id = ?", original.ChannelId).Update("used_quota", gorm.Expr("used_quota + ?", delta))
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return errors.New("channel unavailable")
			}
			if deptID > 0 {
				result = tx.Model(&TokenDept{}).Where("id = ? AND user_id = ?", deptID, original.UserId).Update("used_quota", gorm.Expr("used_quota + ?", delta))
				if result.Error != nil {
					return result.Error
				}
				if result.RowsAffected != 1 {
					return errors.New("token department unavailable")
				}
			}
		}
		if DB == LOG_DB {
			if err := projectUsageReconciliationLog(tx, receipt); err != nil {
				return err
			}
			receipt.LogUpdated = true
			return tx.Model(receipt).Update("log_updated", true).Error
		}
		return nil
		})
	}
	if common.BatchUpdateEnabled {
		err = withBatchUpdateBarrier(apply)
	} else {
		err = apply()
	}
	if err != nil {
		if cacheFencePrepared {
			_ = releaseUsageReconciliationCacheFence(receipt)
		}
		return nil, false, err
	}
	if receipt.CacheSyncStatus == UsageReconciliationCacheSyncPending || receipt.CacheSyncStatus == UsageReconciliationCacheSyncFailed {
		// The SQL correction is already committed. Cache projection failures are
		// durable and retried by the background worker; never apply money twice.
		_ = SyncUsageReconciliationCache(receipt)
	} else if cacheFencePrepared {
		_ = releaseUsageReconciliationCacheFence(receipt)
	}
	return receipt, alreadyApplied, nil
}

func projectUsageReconciliationLog(db *gorm.DB, receipt *UsageReconciliation) error {
	var original, corrected Log
	if err := common.UnmarshalJsonStr(receipt.OriginalLog, &original); err != nil {
		return err
	}
	if err := common.UnmarshalJsonStr(receipt.CorrectedLog, &corrected); err != nil {
		return err
	}
	row := db.Model(&Log{}).Where("id = ? AND request_id = ? AND type = ? AND source_id = ?",
		original.Id, original.RequestId, LogTypeConsume, 0)
	for range 3 {
		var current Log
		if err := row.Session(&gorm.Session{}).Clauses(clause.Locking{Strength: "UPDATE"}).Take(&current).Error; err != nil {
			return err
		}
		other, err := preserveUsageLookupRecovery(current.Other, corrected.Other)
		if err != nil {
			return err
		}
		// A retried projection may already be complete, with newer lookup evidence.
		if current.Quota == corrected.Quota && current.Other == other &&
			current.PromptTokens == corrected.PromptTokens && current.CompletionTokens == corrected.CompletionTokens &&
			current.UsageBackfillStatus == corrected.UsageBackfillStatus {
			return nil
		}
		originalWithRecovery, err := preserveUsageLookupRecovery(current.Other, original.Other)
		if err != nil { return err }
		if current.Quota != original.Quota || current.PromptTokens != original.PromptTokens ||
			current.CompletionTokens != original.CompletionTokens || current.Other != originalWithRecovery {
			return ErrUsageReconciliationConflict
		}
		result := row.Session(&gorm.Session{}).Where("quota = ? AND other = ?", current.Quota, current.Other).
			Updates(map[string]any{"quota": corrected.Quota, "prompt_tokens": corrected.PromptTokens,
				"completion_tokens": corrected.CompletionTokens, "other": other, "usage_backfill_status": corrected.UsageBackfillStatus})
		if result.Error != nil || result.RowsAffected == 1 {
			return result.Error
		}
	}
	return ErrUsageReconciliationConflict
}

func ProjectUsageReconciliation(receipt *UsageReconciliation) error {
	if receipt.LogUpdated {
		return nil
	}
	if err := projectUsageReconciliationLog(LOG_DB, receipt); err != nil {
		return err
	}
	if err := DB.Model(receipt).Update("log_updated", true).Error; err != nil {
		return err
	}
	receipt.LogUpdated = true
	return nil
}
