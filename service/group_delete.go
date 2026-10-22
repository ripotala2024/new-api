package service

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"gorm.io/gorm"
)

// GroupDeleteResult 是删除执行后的真实变更统计。
type GroupDeleteResult struct {
	// 令牌被改写的行数（摘掉该分组）
	Tokens int `json:"tokens"`
	// 其中级联后无任何分组、退化为跟随用户默认分组的令牌数
	TokensBecameEmpty int `json:"tokens_became_empty"`
	// users.group 回落 default 的用户数
	Users          int      `json:"users"`
	OptionsUpdated []string `json:"options_updated"`
}

// validateDelete 校验分组删除参数。返回 nil 表示通过。
func validateDelete(groupName string) error {
	groupName = strings.TrimSpace(groupName)
	if groupName == "" {
		return errors.New("分组名不能为空")
	}
	// 保留分组守卫：与 rename 共用 reservedGroupNames。
	// default 是 users.group 的回落目标与系统默认分组，auto 是多分组路由的特殊标记，
	// 删除任一都会让大量令牌与用户失去兜底。
	if _, ok := reservedGroupNames[groupName]; ok {
		return errors.New("保留分组（default/auto）不可删除")
	}
	return nil
}

// deleteGroupFromTokens 从所有引用该分组的令牌中摘掉它。
//
// 逐行 SELECT-UPDATE 而非批量 SQL：groups 是 JSON 数组，需解析后按元素精确比对
// （分组名可能互为前缀），且摘掉后要靠 NormalizeGroups 重建
// 「groups[0] == group」不变式——剩余分组会自动顶到首位，令牌继续可用。
//
// 返回 (改写行数, 其中变为无分组的行数)。
func deleteGroupFromTokens(tx *gorm.DB, groupName string) (int, int, error) {
	// 复用影响分析的扫描口径，保证 preview 数字与实际改写行数一致
	refs, err := scanTokensReferencingGroupTx(tx, groupName)
	if err != nil {
		return 0, 0, err
	}

	affected := 0
	becameEmpty := 0
	for _, ref := range refs {
		remaining := remainingGroupsAfterRemoval(ref, groupName)

		var newGroup, newGroups string
		if len(remaining) == 0 {
			// NormalizeGroups 规则 4：无分组是合法态，等同于新建令牌的默认状态，
			// 运行时跟随所属用户的默认分组（倍率可能变化，已在 preview 中告知管理员）
			becameEmpty++
		} else {
			token := model.Token{Group: remaining[0]}
			encoded, err := common.Marshal(remaining)
			if err != nil {
				return affected, becameEmpty, err
			}
			token.Groups = string(encoded)
			// 重建「groups[0] == group」不变式并保序去重
			token.NormalizeGroups()
			newGroup, newGroups = token.Group, token.Groups
		}

		// 用 map 而非结构体：置空场景会产生零值，结构体形式的 Updates 会跳过
		if err := tx.Model(&model.Token{}).Where("id = ?", ref.Id).
			Updates(map[string]any{
				"group":  newGroup,
				"groups": newGroups,
			}).Error; err != nil {
			return affected, becameEmpty, err
		}
		affected++
	}
	return affected, becameEmpty, nil
}

// deleteGroupFromUsers 把 users.group 等于该分组的用户回落到 default。
//
// Why 回落而非置空：users.group 没有「剩余首位」可退，且空分组会让
// GetUserUsableGroups 的用户自身分组兜底分支失效；default 是系统默认分组，
// 与新注册用户的初始值一致（model/user.go 的 gorm default:'default'）。
func deleteGroupFromUsers(tx *gorm.DB, groupName string) (int, error) {
	groupCol := model.GetGroupCol()
	res := tx.Model(&model.User{}).Where(groupCol+" = ?", groupName).Update("group", "default")
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}

// deleteGroupFromOptions 遍历所有 option key 的删除改写函数，按需改写并 UPDATE option 表。
// 返回 (实际更新的 key 列表, 内存回写用的 patch 列表, 错误)。
// 单个 option 改写失败仅记日志跳过；DB 写入失败则中断并回滚。
func deleteGroupFromOptions(tx *gorm.DB, groupName string) ([]string, []optionPatch, error) {
	updated := make([]string, 0)
	patches := make([]optionPatch, 0)
	keyCol := model.GetKeyCol()

	for key, rewriter := range deleteOptionKeyRewriters() {
		var opt model.Option
		err := tx.Where(keyCol+" = ?", key).First(&opt).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		newVal, changed, rerr := rewriter(opt.Value, groupName)
		if rerr != nil {
			common.SysLog("group delete: option " + key + " rewrite failed: " + rerr.Error())
			continue
		}
		if !changed {
			continue
		}
		if err := tx.Model(&model.Option{}).Where(keyCol+" = ?", key).Update("value", newVal).Error; err != nil {
			return nil, nil, err
		}
		updated = append(updated, key)
		patches = append(patches, optionPatch{Key: key, NewValue: newVal})
	}
	return updated, patches, nil
}

// previewDeleteOptionKeys 只读地列出删除该分组会改写哪些 option key。
func previewDeleteOptionKeys(groupName string) ([]string, error) {
	updated := make([]string, 0)
	keyCol := model.GetKeyCol()

	for key, rewriter := range deleteOptionKeyRewriters() {
		var opt model.Option
		err := model.DB.Where(keyCol+" = ?", key).First(&opt).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		_, changed, rerr := rewriter(opt.Value, groupName)
		if rerr != nil {
			// 单个 option 损坏不应让 preview 整体失败
			common.SysError("group delete preview: rewrite option key=" + key + " failed: " + rerr.Error())
			continue
		}
		if changed {
			updated = append(updated, key)
		}
	}
	return updated, nil
}

// DeleteGroup 全量级联删除分组：DB 事务内更新 tokens / users / options。
// dryRun=true 时事务最终强制回滚（用于预检），返回真实的受影响计数。
// 事务提交后才回写内存配置与失效缓存；失败时 DB 完全回滚。
//
// channels.group 与 abilities.group 刻意不处理：分组从 GroupRatio 消失后，
// middleware/auth.go 的 ContainsGroupRatio 已拦掉该分组的全部流量，渠道上的
// 残留组名是死重量而非故障源。若一并摘掉，管理员想恢复须逐个渠道手工加回；
// 保留则重建同名分组即全部复活。
func DeleteGroup(groupName string, dryRun bool) (*GroupDeleteResult, error) {
	if err := validateDelete(groupName); err != nil {
		return nil, err
	}
	groupName = strings.TrimSpace(groupName)

	// 与 RenameGroup 共用 groupMutationMutex：并发的改名与删除会相互破坏级联结果
	groupMutationMutex.Lock()
	defer groupMutationMutex.Unlock()

	var result GroupDeleteResult
	var optionPatches []optionPatch

	txErr := model.DB.Transaction(func(tx *gorm.DB) error {
		nTokens, nEmpty, err := deleteGroupFromTokens(tx, groupName)
		if err != nil {
			return err
		}
		result.Tokens = nTokens
		result.TokensBecameEmpty = nEmpty

		nUsers, err := deleteGroupFromUsers(tx, groupName)
		if err != nil {
			return err
		}
		result.Users = nUsers

		opts, patches, err := deleteGroupFromOptions(tx, groupName)
		if err != nil {
			return err
		}
		result.OptionsUpdated = opts
		optionPatches = patches

		if dryRun {
			return errDryRunRollback
		}
		return nil
	})

	if txErr != nil && !errors.Is(txErr, errDryRunRollback) {
		return nil, txErr
	}

	if !dryRun {
		applyOptionPatchesInMemory(optionPatches)
		invalidateGroupCaches(groupName, "")
	}

	return &result, nil
}
