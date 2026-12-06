package model

import (
	"crypto/sha256"
	"encoding/hex"
)

// AnalyticsEmbedGrant is a short-lived authorization receipt issued by the
// New API dashboard PAT authority. Only digests are stored. The Analytics
// instance reads the receipt from its own fixed source PG, never from a
// caller-selected database or authentication origin.
type AnalyticsEmbedGrant struct {
	Hash        string `gorm:"type:varchar(64);primaryKey"`
	UserID      int
	TokenID     int
	TokenRef    string `gorm:"type:varchar(64)"`
	ScopeHash   string `gorm:"type:varchar(64)"`
	Role        int
	AuthVersion int64
	Page        string `gorm:"type:varchar(32)"`
	Parent      string `gorm:"type:varchar(512)"`
	BillWrite   bool
	ExpiresAt   int64 `gorm:"type:bigint;index"`
}

func (AnalyticsEmbedGrant) TableName() string { return "analytics_embed_grants" }

func AnalyticsEmbedGrantHash(raw string) string {
	sum := sha256.Sum256([]byte("analytics-embed-grant-v1|" + raw))
	return hex.EncodeToString(sum[:])
}

func AnalyticsEmbedScopeHash(scopes string) string {
	sum := sha256.Sum256([]byte(scopes))
	return hex.EncodeToString(sum[:])
}

// Expired receipts are never accepted even if cleanup has not run.
func DeleteExpiredAnalyticsEmbedGrants(now int64) error {
	for {
		var hashes []string
		if err := DB.Model(&AnalyticsEmbedGrant{}).Where("expires_at <= ?", now).
			Limit(500).Pluck("hash", &hashes).Error; err != nil {
			return err
		}
		if len(hashes) == 0 {
			return nil
		}
		if err := DB.Where("hash IN ? AND expires_at <= ?", hashes, now).Delete(&AnalyticsEmbedGrant{}).Error; err != nil {
			return err
		}
		if len(hashes) < 500 {
			return nil
		}
	}
}
