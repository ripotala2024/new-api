package service

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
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
				if after, ok := strings.CutPrefix(specialGroup, "-:"); ok {
					// 移除分组
					groupToRemove := after
					delete(groupsCopy, groupToRemove)
				} else if after, ok := strings.CutPrefix(specialGroup, "+:"); ok {
					// 添加分组
					groupToAdd := after
					groupsCopy[groupToAdd] = desc
				} else {
					// 直接添加分组
					groupsCopy[specialGroup] = desc
				}
			}
		}
		// 如果userGroup不在UserUsableGroups中，返回UserUsableGroups + userGroup。
		// 描述是英文源文本，由 web 控制台翻译；管理员配置的描述原样显示。
		if _, ok := groupsCopy[userGroup]; !ok {
			groupsCopy[userGroup] = "User group"
		}
	}
	return groupsCopy
}

func GroupInUserUsableGroups(userGroup, groupName string) bool {
	_, ok := GetUserUsableGroups(userGroup)[groupName]
	return ok
}

func IsUserSelectableGroup(userGroup, groupName string) bool {
	if groupName == "" || groupName == "auto" {
		return false
	}
	return GroupInUserUsableGroups(userGroup, groupName) && ratio_setting.ContainsGroupRatio(groupName)
}

// GetUserAutoGroup 根据用户分组获取自动分组设置
// Keeps our variadic userTag: upstream's body reaches the usable-group map via
// IsUserSelectableGroup -> GroupInUserUsableGroups, which calls
// GetUserUsableGroups WITHOUT a tag. Adopting upstream's signature verbatim would
// silently drop tag-based group resolution for the tag-passing caller
// (service/channel_select.go). So resolve the tagged map here and keep upstream's
// dedup + ratio checks on top of it.
func GetUserAutoGroup(userGroup string, userTag ...string) []string {
	groups := GetUserUsableGroups(userGroup, userTag...)
	autoGroups := make([]string, 0)
	seen := make(map[string]struct{})
	for _, group := range setting.GetAutoGroups() {
		if group == "" || group == "auto" {
			continue
		}
		if _, ok := groups[group]; !ok {
			continue
		}
		if !ratio_setting.ContainsGroupRatio(group) {
			continue
		}
		if _, ok := seen[group]; ok {
			continue
		}
		seen[group] = struct{}{}
		autoGroups = append(autoGroups, group)
	}
	return autoGroups
}

// FilterUserTokenAutoGroups applies current permissions before the current
// per-token limit. It intentionally does not fall back to the global Auto list.
func FilterUserTokenAutoGroups(userGroup string, groups []string) []string {
	maxCount := setting.GetMaxTokenAutoGroups()
	filtered := make([]string, 0, min(len(groups), maxCount))
	seen := make(map[string]struct{})
	for _, group := range groups {
		if !IsUserSelectableGroup(userGroup, group) {
			continue
		}
		if _, ok := seen[group]; ok {
			continue
		}
		seen[group] = struct{}{}
		filtered = append(filtered, group)
		if len(filtered) == maxCount {
			break
		}
	}
	return filtered
}

// GetRequestAutoGroups resolves the ordered Auto groups for the current token.
// The absence of the context value means that the token inherits the complete
// global Auto list; a present (even empty) value is an explicit token snapshot.
//
// 这里从 context 取 user_tag 再传给 GetUserAutoGroup：上游原版调用
// GetUserAutoGroup(userGroup) 不带 tag，会丢掉按 tag 解析可用分组的能力
// （我方 GetUserAutoGroup 保留了 variadic userTag，见该函数注释）。
// 所有调用方都持有 gin.Context，故在此就地恢复，无需改签名。
func GetRequestAutoGroups(c *gin.Context, userGroup string) []string {
	userTag := common.GetContextKeyString(c, constant.ContextKeyUserTag)
	value, ok := common.GetContextKey(c, constant.ContextKeyTokenAutoGroups)
	if !ok {
		return GetUserAutoGroup(userGroup, userTag)
	}
	groups, ok := value.([]string)
	if !ok {
		return []string{}
	}
	return FilterUserTokenAutoGroups(userGroup, groups)
}

// GetGroupsEnabledModels 按 groups 顺序获取各分组启用的模型并去重
func GetGroupsEnabledModels(groups []string) []string {
	seen := make(map[string]struct{})
	models := make([]string, 0)
	for _, group := range groups {
		for _, modelName := range model.GetGroupEnabledModels(group) {
			if _, ok := seen[modelName]; !ok {
				seen[modelName] = struct{}{}
				models = append(models, modelName)
			}
		}
	}
	return models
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
