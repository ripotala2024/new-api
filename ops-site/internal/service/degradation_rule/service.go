package degradationrule

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
)

type Service struct {
	db   *gorm.DB
	repo *opsdb.DegradationRuleRepo
}

func New(db *gorm.DB) *Service {
	return &Service{
		db:   db,
		repo: opsdb.NewDegradationRuleRepo(db),
	}
}

// List 列表查询
func (s *Service) List(ctx context.Context) ([]models.DegradationRule, error) {
	return s.repo.List(ctx)
}

// GetByID 根据 ID 获取规则
func (s *Service) GetByID(ctx context.Context, id int64) (*models.DegradationRule, error) {
	return s.repo.GetByID(ctx, id)
}

// Create 创建规则
func (s *Service) Create(ctx context.Context, uid int, rule *models.DegradationRule) error {
	// 校验规则
	if err := s.validateRule(rule); err != nil {
		return err
	}

	// 审计
	if _, err := audit.Write(ctx, audit.Entry{
		Actor:      audit.UserActor(uid),
		Action:     "degradation_rule.create",
		ObjectType: "degradation_rule",
		After:      rule,
	}); err != nil {
		return err
	}

	return s.repo.Create(ctx, rule)
}

// Update 更新规则
func (s *Service) Update(ctx context.Context, uid int, id int64, rule *models.DegradationRule) error {
	// 获取旧值
	old, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if old == nil {
		return errors.New("rule not found")
	}

	// 校验规则
	if err := s.validateRule(rule); err != nil {
		return err
	}

	// 审计
	if _, err := audit.Write(ctx, audit.Entry{
		Actor:      audit.UserActor(uid),
		Action:     "degradation_rule.update",
		ObjectType: "degradation_rule",
		ObjectID:   fmt.Sprintf("%d", id),
		Before:     old,
		After:      rule,
	}); err != nil {
		return err
	}

	// 设置 ID 并更新
	rule.ID = id
	return s.repo.Update(ctx, rule)
}

// Delete 删除规则
func (s *Service) Delete(ctx context.Context, uid int, id int64) error {
	// 获取旧值
	old, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if old == nil {
		return errors.New("rule not found")
	}

	// 审计
	if _, err := audit.Write(ctx, audit.Entry{
		Actor:      audit.UserActor(uid),
		Action:     "degradation_rule.delete",
		ObjectType: "degradation_rule",
		ObjectID:   fmt.Sprintf("%d", id),
		Before:     old,
	}); err != nil {
		return err
	}

	return s.repo.Delete(ctx, id)
}

// validateRule 校验规则参数（类型感知校验）
func (s *Service) validateRule(rule *models.DegradationRule) error {
	if rule.Name == "" {
		return errors.New("param_invalid: name is required")
	}

	if rule.Type == "" {
		return errors.New("param_invalid: type is required")
	}

	if rule.Action == "" {
		return errors.New("param_invalid: action is required")
	}

	// 类型感知校验
	switch rule.Type {
	case "consecutive_fail":
		if rule.FailCount == nil {
			return errors.New("param_invalid: fail_count is required for consecutive_fail")
		}
		if *rule.FailCount <= 0 {
			return errors.New("param_invalid: fail_count must be positive for consecutive_fail")
		}

	case "window_fail_count":
		if rule.WindowSec == nil {
			return errors.New("param_invalid: window_sec is required for window_fail_count")
		}
		if rule.WindowCount == nil {
			return errors.New("param_invalid: window_count is required for window_fail_count")
		}
		if *rule.WindowSec <= 0 {
			return errors.New("param_invalid: window_sec must be positive for window_fail_count")
		}
		if *rule.WindowCount <= 0 {
			return errors.New("param_invalid: window_count must be positive for window_fail_count")
		}

	default:
		return errors.New("param_invalid: unsupported type, must be consecutive_fail or window_fail_count")
	}

	// 校验 action（根据实际 model，支持 disable/alert/noop）
	if rule.Action != "disable" && rule.Action != "alert" && rule.Action != "noop" {
		return errors.New("param_invalid: unsupported action, must be disable, alert, or noop")
	}

	return nil
}
