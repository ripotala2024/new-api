package service

import (
	"errors"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"gorm.io/gorm"
)

// reservedGroupNames 不可作为 old 或 new 的分组名
var reservedGroupNames = map[string]struct{}{
	"default": {},
	"auto":    {},
}

// groupMutationMutex 进程内串行化分组结构变更（改名 / 删除共用一把锁：
// 并发改名与删除会相互破坏级联结果）。多实例分布式锁不在本期范围。
var groupMutationMutex sync.Mutex

const maxGroupNameLen = 64

// validateRename 校验分组改名参数。返回 nil 表示通过。
// 参数会被 TrimSpace 后再校验，调用方无需自行清洗。
func validateRename(oldName, newName string) error {
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	if oldName == "" {
		return errors.New("旧分组名不能为空")
	}
	if newName == "" {
		return errors.New("新分组名不能为空")
	}
	if oldName == newName {
		return errors.New("新旧分组名不能同名")
	}
	if _, ok := reservedGroupNames[oldName]; ok {
		return errors.New("保留分组（default/auto）不可改名")
	}
	if _, ok := reservedGroupNames[newName]; ok {
		return errors.New("不能改为保留分组名（default/auto）")
	}
	if strings.Contains(newName, ",") {
		return errors.New("新分组名不能包含逗号")
	}
	if len(newName) > maxGroupNameLen {
		return errors.New("新分组名长度超过限制（最多 64 字符）")
	}
	return nil
}

// RenameGroupAffected 是 dry-run / 预检阶段返回的受影响数量统计。
type RenameGroupAffected struct {
	Tokens    int      `json:"tokens"`
	Users     int      `json:"users"`
	Channels  int      `json:"channels"`
	Abilities int      `json:"abilities"`
	Options   []string `json:"options"`
}

// RenameGroupValidation 是预览阶段对参数与冲突的状态汇总。
// 对应 spec §5.1 preview 返回结构中的 validation 子对象。
type RenameGroupValidation struct {
	OldExists       bool `json:"old_exists"`
	NewConflict     bool `json:"new_conflict"`
	IsReserved      bool `json:"is_reserved"`
	NameFormatValid bool `json:"name_format_valid"`
}

// RenameGroupPreview 是 PreviewRenameGroup 的完整返回结构。
type RenameGroupPreview struct {
	OldName    string                `json:"old_name"`
	NewName    string                `json:"new_name"`
	Validation RenameGroupValidation `json:"validation"`
	Affected   RenameGroupAffected   `json:"affected"`
}

// RenameGroupResult 是执行成功后的真实变更统计。
type RenameGroupResult struct {
	Tokens         int      `json:"tokens"`
	Users          int      `json:"users"`
	Channels       int      `json:"channels"`
	Abilities      int      `json:"abilities"`
	OptionsUpdated []string `json:"options_updated"`
}

// errDryRunRollback 用于 dry_run 模式触发事务回滚的哨兵错误（不是真正的失败）。
var errDryRunRollback = errors.New("__dry_run_rollback__")

// optionRewriter 是一个 option JSON 的改写函数签名。
type optionRewriter func(rawJSON, oldName, newName string) (string, bool, error)

// optionKeyRewriters 返回所有可能引用分组名的 option key 与对应改写函数。
// option key 与 model.Option.Key 列存储的字符串完全一致。
func optionKeyRewriters() map[string]optionRewriter {
	return map[string]optionRewriter{
		"GroupRatio":                 renameTopLevelKey,
		"TopupGroupRatio":            renameTopLevelKey,
		"UserUsableGroups":           renameTopLevelKey,
		"ModelRequestRateLimitGroup": renameTopLevelKey,
		"GroupGroupRatio":            renameNestedKey,
		"TagUsableGroups":            renameNestedKey,
		"AutoGroups":                 renameInArray,
		"group_ratio_setting.group_special_usable_group": renameSpecialUsableKey,
	}
}

// optionPatch 是事务结束后需要回写到内存配置的待提交项。
type optionPatch struct {
	Key      string
	NewValue string
}

// renameSingleValueColumn 适用 tokens.group / users.group / abilities.group 等单值精确匹配场景。
// 返回受影响行数。注：WHERE 子句使用 model.GetGroupCol() 拼接以避免 PG 中 group 是保留字的问题；
// Update 第一个参数是字段名，GORM 内部会自动加引号，所以传 "group" 字符串字面量是安全的。
func renameSingleValueColumn(tx *gorm.DB, table, oldName, newName string) (int64, error) {
	col := model.GetGroupCol()
	res := tx.Table(table).Where(col+" = ?", oldName).Update("group", newName)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// renameChannelGroup 处理 channels.group 的逗号分隔多值，逐行 SELECT-UPDATE。
// 返回受影响（值真正变更）的渠道行数。
func renameChannelGroup(tx *gorm.DB, oldName, newName string) (int64, error) {
	col := model.GetGroupCol()
	var channels []model.Channel
	if err := tx.Where(col+" LIKE ?", "%"+oldName+"%").Find(&channels).Error; err != nil {
		return 0, err
	}
	var affected int64
	for _, ch := range channels {
		parts := strings.Split(ch.Group, ",")
		changed := false
		for i, p := range parts {
			if strings.TrimSpace(p) == oldName {
				parts[i] = newName
				changed = true
			}
		}
		if !changed {
			continue
		}
		newGroup := strings.Join(parts, ",")
		if err := tx.Model(&model.Channel{}).Where("id = ?", ch.Id).Update("group", newGroup).Error; err != nil {
			return affected, err
		}
		affected++
	}
	return affected, nil
}

// renameTokenGroups 处理 tokens.groups 的 JSON 数组多值，逐行 SELECT-UPDATE。
// 返回受影响（值真正变更）的令牌行数。
//
// Why 逐行改写而非 SQL REPLACE：分组名之间可能互为前缀（如 "A-测试" 与 "A-测试2"），
// 字符串级替换会误伤。必须解析成数组后按元素精确比对。
//
// 同时写 group 与 groups 两列：groups 首元素被改名时 group 必须同步，
// 否则破坏 Token 的 groups[0] == group 不变式。收敛交给 NormalizeGroups。
func renameTokenGroups(tx *gorm.DB, oldName, newName string) (int64, error) {
	var tokens []model.Token
	if err := tx.Where("groups LIKE ?", "%"+oldName+"%").Find(&tokens).Error; err != nil {
		return 0, err
	}
	var affected int64
	for i := range tokens {
		token := &tokens[i]
		changed, err := applyGroupRenameToToken(token, oldName, newName)
		if err != nil {
			return affected, err
		}
		if !changed {
			// LIKE 粗筛命中但无精确匹配元素（旧名只是其他分组名的子串）
			continue
		}
		if err := tx.Model(&model.Token{}).Where("id = ?", token.Id).
			Updates(map[string]any{"group": token.Group, "groups": token.Groups}).Error; err != nil {
			return affected, err
		}
		affected++
	}
	return affected, nil
}

// applyGroupRenameToToken 把一次分组改名应用到单个令牌的 Group / Groups 字段，
// 并重建「Groups[0] == Group」不变式。仅改内存字段，是否持久化由调用方决定。
// 返回是否发生变更。
//
// Why 两列必须同步改：NormalizeGroups 规则 1 是「Group 非空且不在 Groups 中
// → 插入首位」。若只改 Groups 数组而把 Group 留作旧名，收敛时旧名会被当成
// 「漏填的首位」塞回数组——["X","A"] 改名 X→Y 会得到 ["X","Y","A"]，
// 新名加进去了、旧名没删掉，令牌随后因残留的失效分组名在
// validateTokenGroups 报「无权将令牌分配到分组 X」。
func applyGroupRenameToToken(token *model.Token, oldName, newName string) (bool, error) {
	groups := token.GetGroupsList()
	changed := false
	for i, g := range groups {
		if g == oldName {
			groups[i] = newName
			changed = true
		}
	}
	if token.Group == oldName {
		token.Group = newName
		changed = true
	}
	if !changed {
		return false, nil
	}
	if len(groups) > 0 {
		encoded, err := common.Marshal(groups)
		if err != nil {
			return false, err
		}
		token.Groups = string(encoded)
	}
	// 重建不变式并保序去重（覆盖 groups 同时含新旧名的情况）
	token.NormalizeGroups()
	return true, nil
}

// renameOptionGroups 遍历所有 option key rewriter，按需改写并 UPDATE option 表。
// 返回 (实际更新的 option key 列表, 同步用于内存回写的 patch 列表, 错误)。
// 单个 option 改写函数失败仅记日志、跳过；DB 写入失败则中断并回滚。
func renameOptionGroups(tx *gorm.DB, oldName, newName string) ([]string, []optionPatch, error) {
	updated := make([]string, 0)
	patches := make([]optionPatch, 0)
	keyCol := model.GetKeyCol()

	for key, rewriter := range optionKeyRewriters() {
		var opt model.Option
		err := tx.Where(keyCol+" = ?", key).First(&opt).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		newVal, changed, rerr := rewriter(opt.Value, oldName, newName)
		if rerr != nil {
			common.SysLog("group rename: option " + key + " rewrite failed: " + rerr.Error())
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

// RenameGroup 全量级联重命名分组：DB 事务内更新 tokens / users / channels / abilities / options，
// dryRun=true 时事务最终强制回滚（用于预检），返回真实的受影响计数。
// 事务提交后才回写内存配置与失效缓存；失败时 DB 完全回滚。
func RenameGroup(oldName, newName string, dryRun bool) (*RenameGroupResult, error) {
	if err := validateRename(oldName, newName); err != nil {
		return nil, err
	}

	groupMutationMutex.Lock()
	defer groupMutationMutex.Unlock()

	var result RenameGroupResult
	var optionPatches []optionPatch

	txErr := model.DB.Transaction(func(tx *gorm.DB) error {
		// 先改 groups 数组（内部会同步该行的 group 列以维护不变式），
		// 再兜底处理 groups 为空、仅 group 命中的行。
		// 统计口径与 PreviewRenameGroup 同源：先按 id 去重数出真实受影响令牌数，
		// 再执行改写。两个改写函数各自的 RowsAffected 不能相加——同时命中
		// group 与 groups[0] 的令牌会被重复计数。
		tokenCount, err := countTokensReferencingGroupTx(tx, oldName)
		if err != nil {
			return err
		}
		result.Tokens = tokenCount

		if _, err := renameTokenGroups(tx, oldName, newName); err != nil {
			return err
		}
		if _, err := renameSingleValueColumn(tx, "tokens", oldName, newName); err != nil {
			return err
		}

		n2, err := renameSingleValueColumn(tx, "users", oldName, newName)
		if err != nil {
			return err
		}
		result.Users = int(n2)

		n3, err := renameChannelGroup(tx, oldName, newName)
		if err != nil {
			return err
		}
		result.Channels = int(n3)

		n4, err := renameSingleValueColumn(tx, "abilities", oldName, newName)
		if err != nil {
			return err
		}
		result.Abilities = int(n4)

		opts, patches, err := renameOptionGroups(tx, oldName, newName)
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
		invalidateGroupCaches(oldName, newName)
	}

	return &result, nil
}

// applyOptionPatchesInMemory 事务提交后回写到对应内存配置。这些刷新函数自带锁，幂等且独立。
// 失败仅记日志，不影响其他 patch。
//
// Why: common.OptionMap 是 GET /api/option/ 直接读取的内存快照；若仅刷新业务模块内存
// （ratio_setting / setting），common.OptionMap 仍保留旧 JSON，前端会显示旧分组名，
// 直到 model.SyncOptions 周期任务（默认 60s）从 DB 回灌才会生效——表现为"过段时间又生效"。
func applyOptionPatchesInMemory(patches []optionPatch) {
	if len(patches) > 0 {
		common.OptionMapRWMutex.Lock()
		for _, p := range patches {
			common.OptionMap[p.Key] = p.NewValue
		}
		common.OptionMapRWMutex.Unlock()
	}
	for _, p := range patches {
		var err error
		switch p.Key {
		case "GroupRatio":
			err = ratio_setting.UpdateGroupRatioByJSONString(p.NewValue)
		case "TopupGroupRatio":
			err = common.UpdateTopupGroupRatioByJSONString(p.NewValue)
		case "GroupGroupRatio":
			err = ratio_setting.UpdateGroupGroupRatioByJSONString(p.NewValue)
		case "UserUsableGroups":
			err = setting.UpdateUserUsableGroupsByJSONString(p.NewValue)
		case "TagUsableGroups":
			err = setting.UpdateTagUsableGroupsByJSONString(p.NewValue)
		case "AutoGroups":
			err = setting.UpdateAutoGroupsByJsonString(p.NewValue)
		case "ModelRequestRateLimitGroup":
			err = setting.UpdateModelRequestRateLimitGroupByJSONString(p.NewValue)
		case "group_ratio_setting.group_special_usable_group":
			err = ratio_setting.UpdateGroupSpecialUsableGroupByJSONString(p.NewValue)
		}
		if err != nil {
			common.SysLog("group rename: apply option patch in-memory failed key=" + p.Key + " err=" + err.Error())
		}
	}
}

// invalidateGroupCaches 改名后失效相关缓存（失败仅记日志，不阻塞主流程）。
// 粗粒度做法：清空整组 token / user_group 缓存，让下次访问时重建；channel 缓存直接重建。
func invalidateGroupCaches(oldName, newName string) {
	_ = oldName
	_ = newName
	if common.RedisEnabled {
		if err := common.RedisDelKeysByPattern("token:*"); err != nil {
			common.SysLog("group rename: invalidate token cache failed: " + err.Error())
		}
		if err := common.RedisDelKeysByPattern("user_group:*"); err != nil {
			common.SysLog("group rename: invalidate user_group cache failed: " + err.Error())
		}
	}
	model.InitChannelCache()
}

// PreviewRenameGroup 仅查询，不开事务，不改库。
// 即使参数校验失败也尽量返回 validation 状态，让前端能展示各项检查结果；
// 仅在不可恢复错误（DB 故障）时返回 error。
func PreviewRenameGroup(oldName, newName string) (*RenameGroupPreview, error) {
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)

	preview := &RenameGroupPreview{
		OldName: oldName,
		NewName: newName,
		Affected: RenameGroupAffected{
			Options: make([]string, 0),
		},
	}

	// validation: 名称格式 / 保留名 / 同名 等可在不查 DB 的情况下确定
	_, oldReserved := reservedGroupNames[oldName]
	_, newReserved := reservedGroupNames[newName]
	preview.Validation.IsReserved = oldReserved
	preview.Validation.NameFormatValid = newName != "" &&
		oldName != "" &&
		oldName != newName &&
		!strings.Contains(newName, ",") &&
		len(newName) <= maxGroupNameLen &&
		!newReserved

	// 受影响计数：始终计算，让前端在 validation 失败时也能看到 0/0/0。
	// 当 oldName 为空时跳过 DB 查询（无意义），保留 affected 全 0。
	groupCol := model.GetGroupCol()
	keyCol := model.GetKeyCol()

	if oldName != "" {
		var n int64
		// 口径必须与 RenameGroup 执行侧一致：同时覆盖 group 单值列与 groups JSON 数组，
		// 并按 token.id 去重。此前这里只查 group 列，导致 groups=["A","X"] 这类
		// 非首位命中的令牌预览数不到、执行时却会被改写。
		tokenCount, err := CountTokensReferencingGroup(oldName)
		if err != nil {
			return nil, err
		}
		preview.Affected.Tokens = tokenCount

		if err := model.DB.Table("users").Where(groupCol+" = ?", oldName).Count(&n).Error; err != nil {
			return nil, err
		}
		preview.Affected.Users = int(n)

		if err := model.DB.Table("abilities").Where(groupCol+" = ?", oldName).Count(&n).Error; err != nil {
			return nil, err
		}
		preview.Affected.Abilities = int(n)

		// channels 多值，先 LIKE 拉回内存精确判断
		var channels []model.Channel
		if err := model.DB.Where(groupCol+" LIKE ?", "%"+oldName+"%").Find(&channels).Error; err != nil {
			return nil, err
		}
		for _, ch := range channels {
			for _, p := range strings.Split(ch.Group, ",") {
				if strings.TrimSpace(p) == oldName {
					preview.Affected.Channels++
					break
				}
			}
		}
	}

	// option 表：遍历 8 个 key，统计哪些会变更；并对 GroupRatio 检测 newName 冲突。
	groupRatioConflict := false
	for key, rewriter := range optionKeyRewriters() {
		var opt model.Option
		err := model.DB.Where(keyCol+" = ?", key).First(&opt).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if key == "GroupRatio" && newName != "" {
			// 仅对 GroupRatio 顶层 key 检查 newName 是否已存在
			var m map[string]any
			if uerr := common.UnmarshalJsonStr(opt.Value, &m); uerr != nil {
				// 解析失败：保守视为冲突，提示前端注意
				common.SysError("group rename preview: unmarshal GroupRatio failed: " + uerr.Error())
				groupRatioConflict = true
			} else if _, exists := m[newName]; exists {
				groupRatioConflict = true
			}
		}
		_, changed, rerr := rewriter(opt.Value, oldName, newName)
		if rerr != nil {
			// 单个 option 损坏不应让 preview 整体失败，记日志后继续
			common.SysError("group rename preview: rewrite option key=" + key + " failed: " + rerr.Error())
			continue
		}
		if changed {
			preview.Affected.Options = append(preview.Affected.Options, key)
		}
	}

	preview.Validation.NewConflict = groupRatioConflict
	preview.Validation.OldExists = preview.Affected.Tokens > 0 ||
		preview.Affected.Users > 0 ||
		preview.Affected.Channels > 0 ||
		preview.Affected.Abilities > 0 ||
		len(preview.Affected.Options) > 0

	return preview, nil
}
