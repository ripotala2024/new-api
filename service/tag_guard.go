package service

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
)

// reservedTagNames 为保留标签，不参与删除拦截。
// "default" 控制无标签用户的可见分组，本身不对应任何 users.tag 值。
var reservedTagNames = map[string]struct{}{
	"default": {},
}

// diffRemovedTags 对比新旧 TagUsableGroups 配置的顶层 key，
// 返回"旧有、新无"的标签名（即被删除或被改名移除的 key），排除保留标签。
func diffRemovedTags(oldJSON, newJSON string) ([]string, error) {
	oldKeys, err := topLevelKeys(oldJSON)
	if err != nil {
		return nil, err
	}
	newKeys, err := topLevelKeys(newJSON)
	if err != nil {
		return nil, err
	}
	removed := make([]string, 0)
	for k := range oldKeys {
		if _, reserved := reservedTagNames[k]; reserved {
			continue
		}
		if _, stillExists := newKeys[k]; !stillExists {
			removed = append(removed, k)
		}
	}
	return removed, nil
}

// topLevelKeys 解析 TagUsableGroups JSON，返回顶层 key 集合。空串视为空集。
func topLevelKeys(rawJSON string) (map[string]struct{}, error) {
	keys := make(map[string]struct{})
	if strings.TrimSpace(rawJSON) == "" {
		return keys, nil
	}
	var parsed map[string]map[string]string
	if err := common.UnmarshalJsonStr(rawJSON, &parsed); err != nil {
		return nil, err
	}
	for k := range parsed {
		keys[k] = struct{}{}
	}
	return keys, nil
}

// CheckTagUsableGroupsRemoval 在保存新的 TagUsableGroups 前校验引用完整性。
// 若有标签被移除（删除或改名）但仍被用户引用，则返回 error 阻止保存。
// newJSON 为待保存配置，旧配置取自当前内存。
// 与 RenameTag 共用 tagRenameMutex，避免「改名」与「整体保存旧快照」并发互相覆盖。
func CheckTagUsableGroupsRemoval(newJSON string) error {
	tagRenameMutex.Lock()
	defer tagRenameMutex.Unlock()
	oldJSON := setting.TagUsableGroups2JSONString()
	removed, err := diffRemovedTags(oldJSON, newJSON)
	if err != nil {
		// 解析失败不应阻断保存（可能是首次配置或格式变化），记日志放行
		common.SysLog("CheckTagUsableGroupsRemoval diff failed: " + err.Error())
		return nil
	}
	if len(removed) == 0 {
		return nil
	}
	counts, err := model.CountUsersByTags(removed)
	if err != nil {
		return err
	}
	inUse := make([]string, 0)
	for _, tag := range removed {
		if counts[tag] > 0 {
			inUse = append(inUse, fmt.Sprintf("%s（%d 个用户）", tag, counts[tag]))
		}
	}
	if len(inUse) > 0 {
		return fmt.Errorf("以下标签仍被用户使用，无法删除：%s。如需改名请使用标签改名功能；如需删除请先调整相关用户的标签", strings.Join(inUse, "、"))
	}
	return nil
}
