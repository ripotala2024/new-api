package model

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

type TokenDept struct {
	Id                 int            `json:"id" gorm:"primaryKey"`
	UserId             int            `json:"user_id" gorm:"index;not null"`
	Name               string         `json:"name" gorm:"type:varchar(100);not null"`
	QuotaLimit         int            `json:"quota_limit" gorm:"type:int;default:0"`
	UsedQuota          int            `json:"used_quota" gorm:"type:int;default:0"`
	ModelLimitsEnabled bool           `json:"model_limits_enabled" gorm:"default:false"`
	ModelLimits        string         `json:"model_limits" gorm:"type:text"`
	Status             int            `json:"status" gorm:"type:int;default:1"`
	CreatedAt          int64          `json:"created_at" gorm:"bigint"`
	DeletedAt          gorm.DeletedAt `json:"-" gorm:"index"`
}

func (td *TokenDept) GetModelLimits() []string {
	if td.ModelLimits == "" {
		return []string{}
	}
	return strings.Split(td.ModelLimits, ",")
}

func (td *TokenDept) GetModelLimitsMap() map[string]bool {
	limits := td.GetModelLimits()
	limitsMap := make(map[string]bool)
	for _, limit := range limits {
		limitsMap[limit] = true
	}
	return limitsMap
}

func GetAllTokenDeptsByUserId(userId int, offset int, limit int) ([]*TokenDept, int64, error) {
	var depts []*TokenDept
	var total int64
	query := DB.Model(&TokenDept{}).Where("user_id = ?", userId)
	err := query.Count(&total).Error
	if err != nil {
		return nil, 0, err
	}
	err = query.Order("id desc").Offset(offset).Limit(limit).Find(&depts).Error
	return depts, total, err
}

func GetTokenDeptById(id int) (*TokenDept, error) {
	var dept TokenDept
	err := DB.First(&dept, "id = ?", id).Error
	return &dept, err
}

func GetTokenDeptByIds(id int, userId int) (*TokenDept, error) {
	var dept TokenDept
	err := DB.First(&dept, "id = ? AND user_id = ?", id, userId).Error
	return &dept, err
}

func GetUserTokenDeptsQuotaSum(userId int, excludeId int) (int, error) {
	var sum int
	query := DB.Model(&TokenDept{}).Where("user_id = ?", userId)
	if excludeId > 0 {
		query = query.Where("id != ?", excludeId)
	}
	err := query.Select("COALESCE(SUM(quota_limit), 0)").Scan(&sum).Error
	return sum, err
}

func GetTokensByDeptId(deptId int, userId int) ([]*Token, error) {
	var tokens []*Token
	err := DB.Where("dept_id = ? AND user_id = ?", deptId, userId).Find(&tokens).Error
	return tokens, err
}

func CountTokensByDeptId(deptId int) (int64, error) {
	var count int64
	err := DB.Model(&Token{}).Where("dept_id = ?", deptId).Count(&count).Error
	return count, err
}

func UnlinkTokensFromDept(deptId int) error {
	return DB.Model(&Token{}).Where("dept_id = ?", deptId).Update("dept_id", 0).Error
}

// GetTokensRemainQuotaSumByDeptId returns the sum of remain_quota for all tokens in a dept.
func GetTokensRemainQuotaSumByDeptId(deptId int, excludeTokenId int) (int, error) {
	var sum int
	query := DB.Model(&Token{}).Where("dept_id = ?", deptId)
	if excludeTokenId > 0 {
		query = query.Where("id != ?", excludeTokenId)
	}
	err := query.Select("COALESCE(SUM(remain_quota), 0)").Scan(&sum).Error
	return sum, err
}

func UpdateTokenDeptUsedQuota(deptId int, delta int) error {
	return DB.Model(&TokenDept{}).Where("id = ?", deptId).
		Update("used_quota", gorm.Expr("used_quota + ?", delta)).Error
}

func RecalcTokenDeptUsedQuota(deptId int) error {
	var sum int
	err := DB.Model(&Token{}).Where("dept_id = ?", deptId).
		Select("COALESCE(SUM(used_quota), 0)").Scan(&sum).Error
	if err != nil {
		return err
	}
	return DB.Model(&TokenDept{}).Where("id = ?", deptId).Update("used_quota", sum).Error
}

func (td *TokenDept) Insert() error {
	td.CreatedAt = common.GetTimestamp()
	return DB.Create(td).Error
}

func (td *TokenDept) Update() error {
	return DB.Model(td).Select("name", "quota_limit", "model_limits_enabled", "model_limits", "status").Updates(td).Error
}

func (td *TokenDept) Delete() error {
	if td.Id == 0 {
		return errors.New("id 为空")
	}
	if err := UnlinkTokensFromDept(td.Id); err != nil {
		return err
	}
	return DB.Delete(td).Error
}

func GetAllTokenDepts(userId int, offset int, limit int) ([]*TokenDept, int64, error) {
	var depts []*TokenDept
	var total int64
	query := DB.Model(&TokenDept{})
	if userId > 0 {
		query = query.Where("user_id = ?", userId)
	}
	err := query.Count(&total).Error
	if err != nil {
		return nil, 0, err
	}
	err = query.Order("id desc").Offset(offset).Limit(limit).Find(&depts).Error
	return depts, total, err
}

// IsTokenDeptNameDuplicated checks if a token dept name already exists for the user (excluding excludeId).
func IsTokenDeptNameDuplicated(userId int, excludeId int, name string) (bool, error) {
	var count int64
	query := DB.Model(&TokenDept{}).Where("user_id = ? AND name = ?", userId, name)
	if excludeId > 0 {
		query = query.Where("id != ?", excludeId)
	}
	err := query.Count(&count).Error
	return count > 0, err
}

// AssignTokensToDept sets the dept_id for the given token IDs (only for the specified user).
func AssignTokensToDept(tokenIds []int, userId int, deptId int) error {
	return DB.Model(&Token{}).Where("id IN ? AND user_id = ?", tokenIds, userId).
		Update("dept_id", deptId).Error
}

// GetDeptIdsOfTokens returns the distinct non-zero dept_ids currently held by the
// given tokens (scoped to one user).
//
// Why this exists: reassigning a token to a new dept leaves the SOURCE dept's
// used_quota still counting the moved token's usage, permanently over-reserving
// its budget. Callers must capture the source dept ids BEFORE the reassignment
// and recalc each one afterwards. Locked by
// TestUpdateTokenDeptTokens_RecalcsSourceDeptUsedQuota.
func GetDeptIdsOfTokens(tokenIds []int, userId int) ([]int, error) {
	if len(tokenIds) == 0 {
		return nil, nil
	}
	var deptIds []int
	err := DB.Model(&Token{}).
		Where("id IN ? AND user_id = ? AND dept_id > 0", tokenIds, userId).
		Distinct().Pluck("dept_id", &deptIds).Error
	return deptIds, err
}

// RecalcAllTokenDeptUsedQuotas recalculates used_quota for ALL token depts
// by summing the used_quota of their assigned tokens.
// Safe to call on startup — idempotent.
func RecalcAllTokenDeptUsedQuotas() error {
	var deptIds []int
	if err := DB.Model(&TokenDept{}).Pluck("id", &deptIds).Error; err != nil {
		return err
	}
	for _, deptId := range deptIds {
		if err := RecalcTokenDeptUsedQuota(deptId); err != nil {
			common.SysLog(fmt.Sprintf("failed to recalc token dept %d used quota: %s", deptId, err.Error()))
		}
	}
	return nil
}
