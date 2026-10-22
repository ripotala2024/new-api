package service

import (
	"strings"

	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

func GetUserUsableGroups(userGroup string, userTag ...string) map[string]string {
	return getUserUsableGroupsFrom(setting.GetUserUsableGroupsCopy(), userGroup, userTag...)
}

// getUserUsableGroupsFrom 是 GetUserUsableGroups 的可注入版本：base 为 UserUsableGroups
// 的起始快照（调用方须自行传入副本，本函数会就地修改）。
//
// Why 需要注入：影响分析要回答「若把分组 X 从 UserUsableGroups 移除，谁会失去它」。
// 复制一份判断逻辑必然与本函数漂移（tag 替换、special 增减、用户自身分组兜底三段），
// 故改为注入 base 让模拟与线上共用同一套求值。
func getUserUsableGroupsFrom(base map[string]string, userGroup string, userTag ...string) map[string]string {
	// 有 tag 且有配置 → 完全替换默认列表
	tag := ""
	if len(userTag) > 0 {
		tag = userTag[0]
	}
	if tag == "" {
		tag = "default"
	}
	tagGroups := setting.GetTagUsableGroups(tag)
	if tagGroups != nil && len(tagGroups) > 0 {
		return tagGroups
	}

	// tag 未配置且无 default 标签 → 走原有逻辑
	groupsCopy := base
	if groupsCopy == nil {
		groupsCopy = make(map[string]string)
	}
	if userGroup != "" {
		specialSettings, b := ratio_setting.GetGroupRatioSetting().GroupSpecialUsableGroup.Get(userGroup)
		if b {
			// 处理特殊可用分组
			for specialGroup, desc := range specialSettings {
				if strings.HasPrefix(specialGroup, "-:") {
					// 移除分组
					groupToRemove := strings.TrimPrefix(specialGroup, "-:")
					delete(groupsCopy, groupToRemove)
				} else if strings.HasPrefix(specialGroup, "+:") {
					// 添加分组
					groupToAdd := strings.TrimPrefix(specialGroup, "+:")
					groupsCopy[groupToAdd] = desc
				} else {
					// 直接添加分组
					groupsCopy[specialGroup] = desc
				}
			}
		}
		// 如果userGroup不在UserUsableGroups中，返回UserUsableGroups + userGroup
		if _, ok := groupsCopy[userGroup]; !ok {
			groupsCopy[userGroup] = "用户分组"
		}
	}
	return groupsCopy
}

func GroupInUserUsableGroups(userGroup, groupName string) bool {
	_, ok := GetUserUsableGroups(userGroup)[groupName]
	return ok
}

// GetUserAutoGroup 根据用户分组获取自动分组设置
func GetUserAutoGroup(userGroup string, userTag ...string) []string {
	groups := GetUserUsableGroups(userGroup, userTag...)
	autoGroups := make([]string, 0)
	for _, group := range setting.GetAutoGroups() {
		if _, ok := groups[group]; ok {
			autoGroups = append(autoGroups, group)
		}
	}
	return autoGroups
}

// GetUserGroupRatio 获取用户使用某个分组的倍率
// userGroup 用户分组
// group 需要获取倍率的分组
func GetUserGroupRatio(userGroup, group string) float64 {
	ratio, ok := ratio_setting.GetGroupGroupRatio(userGroup, group)
	if ok {
		return ratio
	}
	return ratio_setting.GetGroupRatio(group)
}
