package alertrule

import (
	"context"
	"encoding/json"
	"fmt"

	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

var validChannels = map[string]bool{
	"dingtalk": true, "email": true, "webhook": true, "fallback_email": true,
}

func ValidateChannels(channels []string) bool {
	for _, c := range channels {
		if !validChannels[c] {
			return false
		}
	}
	return true
}

type Service struct{ db *gorm.DB }

func New(db *gorm.DB) *Service { return &Service{db: db} }

func (s *Service) List(ctx context.Context, enabled *bool, kind string) ([]opsdb.AlertRule, int64, error) {
	return opsdb.ListAlertRules(ctx, s.db, opsdb.AlertRuleFilter{Enabled: enabled, Kind: kind})
}

func (s *Service) Create(ctx context.Context, uid int, r *opsdb.AlertRule) error {
	if _, err := audit.Write(ctx, audit.Entry{
		Actor: audit.UserActor(uid), Action: "alert_rule.create",
		ObjectType: "alert_rule", After: r,
	}); err != nil {
		return err
	}
	return opsdb.CreateAlertRule(ctx, s.db, r)
}

func (s *Service) Update(ctx context.Context, uid int, id int64, fields map[string]any) error {
	old, err := opsdb.GetAlertRule(ctx, s.db, id)
	if err != nil {
		return err
	}
	if _, err := audit.Write(ctx, audit.Entry{
		Actor: audit.UserActor(uid), Action: "alert_rule.update",
		ObjectType: "alert_rule", ObjectID: fmt.Sprintf("%d", id), Before: old, After: fields,
	}); err != nil {
		return err
	}
	return opsdb.UpdateAlertRule(ctx, s.db, id, fields)
}

func (s *Service) Delete(ctx context.Context, uid int, id int64) error {
	old, err := opsdb.GetAlertRule(ctx, s.db, id)
	if err != nil {
		return err
	}
	if _, err := audit.Write(ctx, audit.Entry{
		Actor: audit.UserActor(uid), Action: "alert_rule.delete",
		ObjectType: "alert_rule", ObjectID: fmt.Sprintf("%d", id), Before: old,
	}); err != nil {
		return err
	}
	return opsdb.SoftDeleteAlertRule(ctx, s.db, id)
}

func ChannelsToJSON(channels []string) string {
	b, _ := json.Marshal(channels)
	return string(b)
}

func ChannelsFromJSON(s string) []string {
	var out []string
	_ = json.Unmarshal([]byte(s), &out)
	return out
}
