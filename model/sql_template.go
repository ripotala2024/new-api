package model

import (
	"errors"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// SqlTemplate 命名 SQL 模板（参见 docs/superpowers/specs/2026-05-25-admin-sql-template-executor-design.md）
type SqlTemplate struct {
	Id           int    `json:"id" gorm:"primaryKey"`
	Name         string `json:"name" gorm:"type:varchar(128);uniqueIndex;not null"`
	DbOp         string `json:"db_op" gorm:"type:varchar(8);not null"`
	SqlText      string `json:"sql_text" gorm:"type:text;not null"`
	ParamsSchema string `json:"params_schema" gorm:"type:text;not null;default:'[]'"`
	Description  string `json:"description" gorm:"type:varchar(512);default:''"`
	MinRole      int    `json:"min_role" gorm:"default:10"`
	AllowedIPs   string `json:"allowed_ips" gorm:"type:text;default:'[]'"`
	Enabled      bool   `json:"enabled" gorm:"index;default:true"`
	MaxRows      int    `json:"max_rows" gorm:"default:1000"`
	TimeoutMs    int    `json:"timeout_ms" gorm:"default:5000"`
	CreatedBy    int    `json:"created_by" gorm:"default:0"`
	UpdatedBy    int    `json:"updated_by" gorm:"default:0"`
	CreatedAt    int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt    int64  `json:"updated_at" gorm:"bigint;index"`
}

// 显式表名以避免 GORM 复数化（与项目其他模型保持一致风格）
func (SqlTemplate) TableName() string { return "sql_templates" }

// BeforeCreate / BeforeUpdate 自动维护毫秒时间戳
func (t *SqlTemplate) BeforeCreate(_ *gorm.DB) error {
	now := common.GetTimestamp() * 1000 // common.GetTimestamp() 返回秒；统一毫秒
	if t.CreatedAt == 0 {
		t.CreatedAt = now
	}
	t.UpdatedAt = now
	return nil
}

func (t *SqlTemplate) BeforeUpdate(_ *gorm.DB) error {
	t.UpdatedAt = common.GetTimestamp() * 1000
	return nil
}

// GetAllSqlTemplates 取出所有模板（含 disabled），用于启动加载
func GetAllSqlTemplates() ([]*SqlTemplate, error) {
	var rows []*SqlTemplate
	if err := DB.Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// GetSqlTemplateByName 按 name 取
func GetSqlTemplateByName(name string) (*SqlTemplate, error) {
	var t SqlTemplate
	if err := DB.Where("name = ?", name).First(&t).Error; err != nil {
		return nil, err
	}
	return &t, nil
}

// GetMaxSqlTemplateUpdatedAt 用于无 Redis 模式的兜底 reload 检查
func GetMaxSqlTemplateUpdatedAt() (int64, error) {
	var maxAt int64
	err := DB.Model(&SqlTemplate{}).Select("COALESCE(MAX(updated_at), 0)").Row().Scan(&maxAt)
	return maxAt, err
}

// UpsertSqlTemplate 创建或更新（按 name），返回创建/更新后的记录
func UpsertSqlTemplate(t *SqlTemplate) error {
	if t.Name == "" {
		return errors.New("template name is required")
	}
	var existing SqlTemplate
	err := DB.Where("name = ?", t.Name).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return DB.Create(t).Error
	}
	if err != nil {
		return err
	}
	t.Id = existing.Id
	t.CreatedAt = existing.CreatedAt
	t.CreatedBy = existing.CreatedBy
	return DB.Save(t).Error
}

// DeleteSqlTemplateByName 按 name 删除
func DeleteSqlTemplateByName(name string) error {
	return DB.Where("name = ?", name).Delete(&SqlTemplate{}).Error
}
