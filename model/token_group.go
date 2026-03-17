package model

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

type TokenGroup struct {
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

func (tg *TokenGroup) GetModelLimits() []string {
	if tg.ModelLimits == "" {
		return []string{}
	}
	return strings.Split(tg.ModelLimits, ",")
}

func (tg *TokenGroup) GetModelLimitsMap() map[string]bool {
	limits := tg.GetModelLimits()
	limitsMap := make(map[string]bool)
	for _, limit := range limits {
		limitsMap[limit] = true
	}
	return limitsMap
}

func GetAllTokenGroupsByUserId(userId int, offset int, limit int) ([]*TokenGroup, int64, error) {
	var groups []*TokenGroup
	var total int64
	query := DB.Model(&TokenGroup{}).Where("user_id = ?", userId)
	err := query.Count(&total).Error
	if err != nil {
		return nil, 0, err
	}
	err = query.Order("id desc").Offset(offset).Limit(limit).Find(&groups).Error
	return groups, total, err
}

func GetTokenGroupById(id int) (*TokenGroup, error) {
	var group TokenGroup
	err := DB.First(&group, "id = ?", id).Error
	return &group, err
}

func GetTokenGroupByIds(id int, userId int) (*TokenGroup, error) {
	var group TokenGroup
	err := DB.First(&group, "id = ? AND user_id = ?", id, userId).Error
	return &group, err
}

func GetUserTokenGroupsQuotaSum(userId int, excludeId int) (int, error) {
	var sum int
	query := DB.Model(&TokenGroup{}).Where("user_id = ?", userId)
	if excludeId > 0 {
		query = query.Where("id != ?", excludeId)
	}
	err := query.Select("COALESCE(SUM(quota_limit), 0)").Scan(&sum).Error
	return sum, err
}

func GetTokensByGroupId(groupId int, userId int) ([]*Token, error) {
	var tokens []*Token
	err := DB.Where("token_group_id = ? AND user_id = ?", groupId, userId).Find(&tokens).Error
	return tokens, err
}

func CountTokensByGroupId(groupId int) (int64, error) {
	var count int64
	err := DB.Model(&Token{}).Where("token_group_id = ?", groupId).Count(&count).Error
	return count, err
}

func UnlinkTokensFromGroup(groupId int) error {
	return DB.Model(&Token{}).Where("token_group_id = ?", groupId).Update("token_group_id", 0).Error
}

func UpdateTokenGroupUsedQuota(groupId int, delta int) error {
	return DB.Model(&TokenGroup{}).Where("id = ?", groupId).
		Update("used_quota", gorm.Expr("used_quota + ?", delta)).Error
}

func RecalcTokenGroupUsedQuota(groupId int) error {
	var sum int
	err := DB.Model(&Token{}).Where("token_group_id = ?", groupId).
		Select("COALESCE(SUM(used_quota), 0)").Scan(&sum).Error
	if err != nil {
		return err
	}
	return DB.Model(&TokenGroup{}).Where("id = ?", groupId).Update("used_quota", sum).Error
}

func (tg *TokenGroup) Insert() error {
	tg.CreatedAt = common.GetTimestamp()
	return DB.Create(tg).Error
}

func (tg *TokenGroup) Update() error {
	return DB.Model(tg).Select("name", "quota_limit", "model_limits_enabled", "model_limits", "status").Updates(tg).Error
}

func (tg *TokenGroup) Delete() error {
	if tg.Id == 0 {
		return errors.New("id 为空")
	}
	if err := UnlinkTokensFromGroup(tg.Id); err != nil {
		return err
	}
	return DB.Delete(tg).Error
}

func GetAllTokenGroups(userId int, offset int, limit int) ([]*TokenGroup, int64, error) {
	var groups []*TokenGroup
	var total int64
	query := DB.Model(&TokenGroup{})
	if userId > 0 {
		query = query.Where("user_id = ?", userId)
	}
	err := query.Count(&total).Error
	if err != nil {
		return nil, 0, err
	}
	err = query.Order("id desc").Offset(offset).Limit(limit).Find(&groups).Error
	return groups, total, err
}

// IsTokenGroupNameDuplicated checks if a token group name already exists for the user (excluding excludeId).
func IsTokenGroupNameDuplicated(userId int, excludeId int, name string) (bool, error) {
	var count int64
	query := DB.Model(&TokenGroup{}).Where("user_id = ? AND name = ?", userId, name)
	if excludeId > 0 {
		query = query.Where("id != ?", excludeId)
	}
	err := query.Count(&count).Error
	return count > 0, err
}

// AssignTokensToGroup sets the token_group_id for the given token IDs (only for the specified user).
func AssignTokensToGroup(tokenIds []int, userId int, groupId int) error {
	return DB.Model(&Token{}).Where("id IN ? AND user_id = ?", tokenIds, userId).
		Update("token_group_id", groupId).Error
}
