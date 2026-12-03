package model

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const usageLookupRecoveryKey = "usage_lookup_recovery"

// RecordUsageLookupRecovery saves the verified upstream usage alongside the original bill.
func RecordUsageLookupRecovery(ctx context.Context, entry *Log, usage *UpstreamUsageLookup) error {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return nil
	}
	raw, err := common.Marshal(struct {
		UpstreamRequestID string               `json:"upstream_request_id"`
		CheckedAt         int64                `json:"checked_at"`
		Usage             *UpstreamUsageLookup `json:"usage"`
	}{entry.UpstreamRequestId, common.GetTimestamp(), usage})
	if err != nil {
		return err
	}
	row := LOG_DB.WithContext(ctx).Model(&Log{}).
		Where("id = ? AND request_id = ? AND type = ? AND source_id = ? AND token_id = ?",
			entry.Id, entry.RequestId, LogTypeConsume, 0, entry.TokenId)
	current := *entry
	for range 3 {
		other, admin, err := splitUsageLookupOther(current.Other)
		if err != nil {
			return err
		}
		if len(admin[usageLookupRecoveryKey]) > 0 {
			return nil
		}
		updated, err := addUsageLookupRecovery(other, admin, raw)
		if err != nil {
			return err
		}
		result := row.Session(&gorm.Session{}).Where("other = ?", current.Other).UpdateColumn("other", updated)
		if result.Error != nil || result.RowsAffected == 1 {
			return result.Error
		}
		if err := row.Session(&gorm.Session{}).Select("other").Take(&current).Error; err != nil {
			return err
		}
	}
	return ErrUsageReconciliationConflict
}

func preserveUsageLookupRecovery(current, corrected string) (string, error) {
	if !strings.Contains(current, usageLookupRecoveryKey) {
		return corrected, nil
	}
	_, admin, err := splitUsageLookupOther(current)
	if err != nil {
		return "", err
	}
	record := admin[usageLookupRecoveryKey]
	if len(record) == 0 {
		return corrected, nil
	}
	target, targetAdmin, err := splitUsageLookupOther(corrected)
	if err != nil {
		return "", err
	}
	if bytes.Equal(targetAdmin[usageLookupRecoveryKey], record) {
		return corrected, nil
	}
	return addUsageLookupRecovery(target, targetAdmin, record)
}

func splitUsageLookupOther(raw string) (map[string]json.RawMessage, map[string]json.RawMessage, error) {
	var other map[string]json.RawMessage
	if err := common.UnmarshalJsonStr(raw, &other); err != nil {
		return nil, nil, err
	}
	if other == nil {
		other = make(map[string]json.RawMessage)
	}
	var admin map[string]json.RawMessage
	if encoded := other["admin_info"]; len(encoded) > 0 {
		if err := common.Unmarshal(encoded, &admin); err != nil {
			return nil, nil, err
		}
	}
	if admin == nil {
		admin = make(map[string]json.RawMessage)
	}
	return other, admin, nil
}

func addUsageLookupRecovery(other, admin map[string]json.RawMessage, raw json.RawMessage) (string, error) {
	admin[usageLookupRecoveryKey] = raw
	encoded, err := common.Marshal(admin)
	if err != nil {
		return "", err
	}
	other["admin_info"] = encoded
	updated, err := common.Marshal(other)
	return string(updated), err
}
