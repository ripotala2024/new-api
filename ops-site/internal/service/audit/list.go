package auditservice

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

type AuditService interface {
	List(ctx context.Context, req ListRequest) (ListResponse, error)
}

type ListRequest struct {
	Actor      *string
	ActorKind  *string
	ObjectType *string
	ObjectID   *string
	Action     *string
	From       *time.Time
	To         *time.Time
	Limit      int
	Offset     int
}

type ListResponse struct {
	Items  []opsdb.AuditLog `json:"items"`
	Total  int64            `json:"total"`
	Limit  int              `json:"limit"`
	Offset int              `json:"offset"`
}

type auditService struct{ db *gorm.DB }

func New(db *gorm.DB) AuditService { return &auditService{db: db} }

func (s *auditService) List(ctx context.Context, req ListRequest) (ListResponse, error) {
	items, total, err := opsdb.ListAuditLogs(ctx, s.db, opsdb.ListAuditLogsFilter{
		Actor: req.Actor, ActorKind: req.ActorKind,
		ObjectType: req.ObjectType, ObjectID: req.ObjectID,
		Action: req.Action, From: req.From, To: req.To,
		Limit: req.Limit, Offset: req.Offset,
	})
	if err != nil {
		return ListResponse{}, err
	}
	return ListResponse{Items: items, Total: total, Limit: req.Limit, Offset: req.Offset}, nil
}
