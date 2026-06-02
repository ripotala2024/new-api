// TODO(Story 0.6): replaced by full auditor with batching + dedup
package audit

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

type stub struct{ db *gorm.DB }

func NewStub(db *gorm.DB) Auditor { return &stub{db: db} }

func (s *stub) Write(ctx context.Context, actor, action, objectType, objectId, beforeJSON, afterJSON, contextJSON string) error {
	row := opsdb.AuditLog{
		Ts:         time.Now(),
		Actor:      actor,
		ObjectType: objectType,
		ObjectId:   objectId,
		Action:     action,
		BeforeJson: beforeJSON,
		AfterJson:  afterJSON,
		Context:    contextJSON,
	}
	return s.db.WithContext(ctx).Create(&row).Error
}
