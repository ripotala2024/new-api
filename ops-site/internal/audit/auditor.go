// 落地路径：替换自 0-4 / 0-5 故事中的 audit stub；签名零变更，回归保证
package audit

import (
	"context"
	"fmt"
	"sync"
	"time"

	common "github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"gorm.io/gorm"
)

// --- 包级全局 db（由 Init 注入） ---

var (
	globalMu sync.RWMutex
	globalDB *gorm.DB
)

// Init 设置全局 db，在 main.go opsdb.Open 之后立即调用。
func Init(db *gorm.DB) {
	globalMu.Lock()
	globalDB = db
	globalMu.Unlock()
}

// Write 是包级审计写入入口（Entry-based API）。调用前必须先调 Init(db)。
func Write(ctx context.Context, entry Entry) (int64, error) {
	if err := entry.Validate(); err != nil {
		return 0, err
	}
	globalMu.RLock()
	db := globalDB
	globalMu.RUnlock()
	if db == nil {
		return 0, fmt.Errorf("audit.Write: audit.Init(db) not called")
	}

	marshal := func(v any) string {
		if v == nil {
			return ""
		}
		b, err := common.Marshal(v)
		if err != nil {
			return ""
		}
		return string(b)
	}

	ctxJSON := ""
	if entry.Context != nil {
		ctxJSON = marshal(entry.Context)
	}

	row := &opsdb.AuditLog{
		Ts:         time.Now().UTC(),
		Actor:      entry.Actor.String(),
		Action:     entry.Action,
		ObjectType: entry.ObjectType,
		ObjectId:   entry.ObjectID,
		BeforeJson: marshal(entry.Before),
		AfterJson:  marshal(entry.After),
		Context:    ctxJSON,
	}
	if err := db.WithContext(ctx).Create(row).Error; err != nil {
		return 0, fmt.Errorf("audit failed: %w", err)
	}
	return row.Id, nil
}

// --- 旧 Auditor 接口兼容层（供 adminclient 继续注入使用，测试零变更） ---

// fullAuditor 实现 Auditor 接口（扁平字符串签名）。
type fullAuditor struct{ db *gorm.DB }

// New 返回真实实现的 Auditor，替换原 NewStub。签名完全一致。
func New(db *gorm.DB) Auditor { return &fullAuditor{db: db} }

func (a *fullAuditor) Write(
	ctx context.Context,
	actor, action, objectType, objectId, beforeJSON, afterJSON, contextJSON string,
) error {
	row := &opsdb.AuditLog{
		Ts:         time.Now().UTC(),
		Actor:      actor,
		Action:     action,
		ObjectType: objectType,
		ObjectId:   objectId,
		BeforeJson: beforeJSON,
		AfterJson:  afterJSON,
		Context:    contextJSON,
	}
	return a.db.WithContext(ctx).Create(row).Error
}
