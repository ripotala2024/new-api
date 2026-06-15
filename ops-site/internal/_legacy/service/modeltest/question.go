package modeltest

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ops-site/internal/audit"
)

// questionsConfigKey 是 system_config 中题库 JSON 的存储键。
const questionsConfigKey = "modeltest_questions_v1"

// validCategories Step2Intelligence 允许的 category 枚举值。
var validCategories = map[string]bool{
	"math": true, "logic": true, "code": true, "chinese": true, "general": true,
}

// Question 单道测试题。
type Question struct {
	ID       string `json:"id"`
	Category string `json:"category,omitempty"` // 仅 Step2 要求
	Prompt   string `json:"prompt"`
}

// QuestionBank 完整题库，按测试步骤分组。
type QuestionBank struct {
	Step1Identity      []Question `json:"step1_identity"`
	Step2Intelligence  []Question `json:"step2_intelligence"`
	Step3OutputControl []Question `json:"step3_output_control"`
}

// GetQuestions 读取题库。
// - 键不存在 / 空字符串 → 写入默认值并返回（首次注入，幂等）。
// - JSON 损坏 → 同样写回默认值并返回（与 absent 行为一致；旧损坏值被覆盖）。
func (s *serviceImpl) GetQuestions(ctx context.Context) (*QuestionBank, error) {
	raw, err := s.d.ConfigRepo.GetValue(ctx, questionsConfigKey)
	if err != nil {
		return nil, err
	}
	if raw == "" {
		return s.seedDefaults(ctx)
	}
	var qb QuestionBank
	if err := common.UnmarshalJsonStr(raw, &qb); err != nil {
		// 损坏：与 absent 行为一致 —— 注入默认值后返回
		return s.seedDefaults(ctx)
	}
	return &qb, nil
}

// UpdateQuestions 校验并持久化题库，写一条 audit 记录。
func (s *serviceImpl) UpdateQuestions(ctx context.Context, qb QuestionBank, actor audit.Actor) error {
	if err := validateQuestionBank(qb); err != nil {
		return err
	}
	// 读取修改前快照（audit before）
	beforeVal, _ := s.d.ConfigRepo.GetValue(ctx, questionsConfigKey)

	bs, err := common.Marshal(qb)
	if err != nil {
		return fmt.Errorf("marshal questions: %w", err)
	}
	newVal := string(bs)

	if err := s.d.ConfigRepo.SetValue(ctx, questionsConfigKey, newVal, actor.String()); err != nil {
		return fmt.Errorf("persist questions: %w", err)
	}

	// 写 audit（忽略 audit 写入失败，不影响主链路）
	if s.d.Auditor != nil {
		_ = s.d.Auditor.Write(ctx,
			actor.String(),
			"modeltest_questions.update",
			"system_config",
			questionsConfigKey,
			beforeVal,
			newVal,
			"",
		)
	}
	return nil
}

// seedDefaults 将内置默认题库写入 system_config 并返回默认题库副本。
// 幂等：updatedBy=system；写入失败时仍返回默认值（不阻塞读路径）。
func (s *serviceImpl) seedDefaults(ctx context.Context) (*QuestionBank, error) {
	def := DefaultQuestions
	bs, err := common.Marshal(def)
	if err != nil {
		return &def, nil
	}
	_ = s.d.ConfigRepo.SetValue(ctx, questionsConfigKey, string(bs), audit.SystemActor().String())
	return &def, nil
}

// validateQuestionBank 校验题库格式约束。
func validateQuestionBank(qb QuestionBank) error {
	if err := validateGroup("step1_identity", qb.Step1Identity, false); err != nil {
		return err
	}
	if err := validateGroup("step2_intelligence", qb.Step2Intelligence, true); err != nil {
		return err
	}
	return validateGroup("step3_output_control", qb.Step3OutputControl, false)
}

// validateGroup 校验单个分组的题目列表。
// - requireCategory=true 时强制 category 必填且在白名单内。
func validateGroup(group string, qs []Question, requireCategory bool) error {
	seen := map[string]bool{}
	for _, q := range qs {
		if strings.TrimSpace(q.ID) == "" {
			return fmt.Errorf("%s: id required", group)
		}
		if seen[q.ID] {
			return fmt.Errorf("%s: duplicate id %q", group, q.ID)
		}
		seen[q.ID] = true
		if strings.TrimSpace(q.Prompt) == "" {
			return fmt.Errorf("%s: prompt required for id=%s", group, q.ID)
		}
		if len([]rune(q.Prompt)) > 2000 {
			return fmt.Errorf("%s: prompt too long for id=%s (max 2000)", group, q.ID)
		}
		if requireCategory {
			if q.Category == "" {
				return fmt.Errorf("%s: category required for id=%s", group, q.ID)
			}
			if !validCategories[q.Category] {
				return fmt.Errorf("%s: invalid category %q for id=%s", group, q.Category, q.ID)
			}
		}
	}
	return errors.Join() // returns nil
}
