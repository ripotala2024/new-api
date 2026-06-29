package service

import (
	"errors"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"

	"gorm.io/gorm"
)

// tagRenameMutex 进程内串行化标签改名。
var tagRenameMutex sync.Mutex

const maxTagNameLen = 64

// validateTagRename 校验标签改名参数。参数会被 TrimSpace 后校验。
func validateTagRename(oldName, newName string) error {
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	if oldName == "" {
		return errors.New("旧标签名不能为空")
	}
	if newName == "" {
		return errors.New("新标签名不能为空")
	}
	if oldName == newName {
		return errors.New("新旧标签名不能同名")
	}
	if _, ok := reservedTagNames[oldName]; ok {
		return errors.New("保留标签（default）不可改名")
	}
	if _, ok := reservedTagNames[newName]; ok {
		return errors.New("不能改为保留标签名（default）")
	}
	if len(newName) > maxTagNameLen {
		return errors.New("新标签名长度超过限制（最多 64 字符）")
	}
	return nil
}

// RenameTagResult 改名成功后的真实变更统计。
type RenameTagResult struct {
	Users        int  `json:"users"`
	OptionUpdate bool `json:"option_updated"`
}

// RenameTagPreview 预检返回结构。
type RenameTagPreview struct {
	OldName       string `json:"old_name"`
	NewName       string `json:"new_name"`
	NameValid     bool   `json:"name_valid"`
	NewConflict   bool   `json:"new_conflict"`
	AffectedUsers int    `json:"affected_users"`
}

// renameTagTopKey 改写 TagUsableGroups JSON 的顶层 tag key（oldName→newName），保留其值。
func renameTagTopKey(rawJSON, oldName, newName string) (string, bool, error) {
	if strings.TrimSpace(rawJSON) == "" {
		return rawJSON, false, nil
	}
	var parsed map[string]map[string]string
	if err := common.UnmarshalJsonStr(rawJSON, &parsed); err != nil {
		return rawJSON, false, err
	}
	v, ok := parsed[oldName]
	if !ok {
		return rawJSON, false, nil
	}
	parsed[newName] = v
	delete(parsed, oldName)
	out, err := common.Marshal(parsed)
	if err != nil {
		return rawJSON, false, err
	}
	return string(out), true, nil
}

// applyTagRenameInMemory 提交成功后刷新内存配置并失效用户缓存。
func applyTagRenameInMemory(optionChanged bool, newOptionValue string) {
	if optionChanged {
		if err := setting.UpdateTagUsableGroupsByJSONString(newOptionValue); err != nil {
			common.SysLog("RenameTag: refresh in-memory config failed: " + err.Error())
		}
		common.OptionMapRWMutex.Lock()
		common.OptionMap["TagUsableGroups"] = newOptionValue
		common.OptionMapRWMutex.Unlock()
	}
	// 失效受影响用户缓存：tag 改名后 UserBase.Tag 旧值缓存须清除
	if common.RedisEnabled {
		if err := common.RedisDelKeysByPattern("user:*"); err != nil {
			common.SysLog("RenameTag: invalidate user cache failed: " + err.Error())
		}
	}
}

// RenameTag 事务级联改名：更新 users.tag + TagUsableGroups 配置 key。
// dryRun=true 时回滚事务，仅返回受影响计数。提交后失效用户缓存。
func RenameTag(oldName, newName string, dryRun bool) (*RenameTagResult, error) {
	if err := validateTagRename(oldName, newName); err != nil {
		return nil, err
	}
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)

	tagRenameMutex.Lock()
	defer tagRenameMutex.Unlock()

	// 冲突检查：新标签名已存在于配置中则拒绝（避免合并语义歧义）
	if setting.GetTagUsableGroups(newName) != nil {
		return nil, errors.New("新标签名已存在，请换一个名称")
	}

	var result RenameTagResult
	var newOptionValue string
	var optionChanged bool

	errSentinel := errors.New("__tag_dry_run_rollback__")
	txErr := model.DB.Transaction(func(tx *gorm.DB) error {
		n, err := model.RenameUserTag(tx, oldName, newName)
		if err != nil {
			return err
		}
		result.Users = int(n)

		oldJSON := setting.TagUsableGroups2JSONString()
		v, changed, rerr := renameTagTopKey(oldJSON, oldName, newName)
		if rerr != nil {
			return rerr
		}
		if changed {
			keyCol := model.GetKeyCol()
			// upsert：行不存在则创建，存在则更新，避免内存与 DB 发散
			opt := model.Option{Key: "TagUsableGroups"}
			if err := tx.Where(keyCol+" = ?", "TagUsableGroups").FirstOrCreate(&opt).Error; err != nil {
				return err
			}
			if err := tx.Model(&model.Option{}).Where(keyCol+" = ?", "TagUsableGroups").Update("value", v).Error; err != nil {
				return err
			}
			newOptionValue = v
			optionChanged = true
		}

		if dryRun {
			return errSentinel
		}
		return nil
	})
	if txErr != nil && !errors.Is(txErr, errSentinel) {
		return nil, txErr
	}
	result.OptionUpdate = optionChanged

	if !dryRun {
		applyTagRenameInMemory(optionChanged, newOptionValue)
	}
	return &result, nil
}

// PreviewRenameTag 仅查询、不改库。
func PreviewRenameTag(oldName, newName string) (*RenameTagPreview, error) {
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	preview := &RenameTagPreview{OldName: oldName, NewName: newName}
	preview.NameValid = validateTagRename(oldName, newName) == nil
	preview.NewConflict = newName != "" && setting.GetTagUsableGroups(newName) != nil
	if oldName != "" {
		counts, err := model.CountUsersByTags([]string{oldName})
		if err != nil {
			return nil, err
		}
		preview.AffectedUsers = int(counts[oldName])
	}
	return preview, nil
}
