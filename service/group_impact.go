package service

import (
	"strings"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"

	"gorm.io/gorm"
)

// GroupImpactKind 描述一次「分组失效」的假设变更类型。
//
// 两者的后果与可逆性不同，故统计口径也不同：
//   - Delete 同时从 GroupRatio 与 UserUsableGroups 移除，不可逆，
//     ContainsGroupRatio 对所有人一视同仁，可直接计数；
//   - Unselect 仅从 UserUsableGroups 移除，可逆，且存在豁免路径
//     （tag 模式替换 / special 的 "+:" 规则 / 用户自身分组兜底），
//     必须按令牌所有者逐个求值，不能按「令牌绑了该分组」直接计数。
type GroupImpactKind string

const (
	GroupImpactDelete   GroupImpactKind = "delete"
	GroupImpactUnselect GroupImpactKind = "unselect"
)

// 受影响令牌的分桶。后果差异极大，不能合并成一个总数展示给管理员。
const (
	// 移除该分组后仍有其他分组可用：仅失去一个降级目标
	GroupImpactBucketRemainOthers = "remain_others"
	// 仅 delete：级联后该令牌无任何分组，退化为跟随所属用户默认分组（计费倍率可能变化）
	GroupImpactBucketBecomeEmpty = "become_empty"
	// 仅 unselect：token.group 即该分组，middleware/auth.go 的可用性校验会直接 403，
	// 请求走不到 channel_select 的多分组降级逻辑，令牌完全不可用
	GroupImpactBucketHeadBroken = "head_broken"
)

// groupImpactCriticalLimit 限制回传的 critical 明细条数，避免超大结果拖垮响应。
const groupImpactCriticalLimit = 200

// groupImpactScanBatch 游标分页批大小
const groupImpactScanBatch = 500

// GroupImpactToken 单个受影响令牌的摘要，供前端展开列表。
type GroupImpactToken struct {
	Id       int    `json:"id"`
	Name     string `json:"name"`
	UserId   int    `json:"user_id"`
	Username string `json:"username"`
	Bucket   string `json:"bucket"`
}

// GroupImpact 是一次分组失效的影响分析结果。
type GroupImpact struct {
	GroupName string          `json:"group_name"`
	Kind      GroupImpactKind `json:"kind"`

	Tokens             int `json:"tokens"`
	TokensRemainOthers int `json:"tokens_remain_others"`
	TokensBecomeEmpty  int `json:"tokens_become_empty"`
	TokensHeadBroken   int `json:"tokens_head_broken"`

	Users   int      `json:"users"`
	Options []string `json:"options"`

	Critical          []GroupImpactToken `json:"critical"`
	CriticalTruncated bool               `json:"critical_truncated"`
}

// groupTokenRef 是扫描阶段的中间结果：命中该分组的令牌及其分组构成。
type groupTokenRef struct {
	Id     int
	Name   string
	UserId int
	Group  string
	Groups []string
}

// scanTokensReferencingGroup 扫描所有引用 groupName 的令牌，按 token.id 去重。
//
// 这是 delete / unselect / rename preview 共用的唯一扫描入口。
//
// Why 单源：此前 PreviewRenameGroup 只查 group 单值列，而 RenameGroup 执行时是
// 「groups 数组扫描 + group 单值扫描」两者相加，导致 groups=["A","X"] 这类非首位
// 命中的令牌 preview 数不到、execute 会改，而首位命中的令牌被两个函数各计一次。
// 统计与执行必须同源，否则预览数字不可信。
//
// Why LIKE 仅作粗筛：分组名之间可能互为前缀（如 "A-测试" 与 "A-测试2"），
// 字符串级匹配会误伤，必须解析成数组后按元素精确比对。
func scanTokensReferencingGroup(groupName string) ([]groupTokenRef, error) {
	return scanTokensReferencingGroupTx(model.DB, groupName)
}

// scanTokensReferencingGroupTx 是 scanTokensReferencingGroup 的事务内版本，
// 供 RenameGroup / DeleteGroup 在事务中复用同一套扫描口径。
func scanTokensReferencingGroupTx(db *gorm.DB, groupName string) ([]groupTokenRef, error) {
	if groupName == "" {
		return nil, nil
	}
	groupCol := model.GetGroupCol()
	refs := make([]groupTokenRef, 0)
	lastId := 0
	for {
		var tokens []model.Token
		// 按 id 游标分页：Offset 会因并发写入导致行序变化而漏行（同 model/main.go 的既有做法）
		err := db.
			Where("id > ?", lastId).
			Where(groupCol+" = ? OR groups LIKE ?", groupName, "%"+groupName+"%").
			Order("id asc").
			Limit(groupImpactScanBatch).
			Find(&tokens).Error
		if err != nil {
			return nil, err
		}
		if len(tokens) == 0 {
			break
		}
		for i := range tokens {
			token := &tokens[i]
			lastId = token.Id

			groups := token.GetGroupsList()
			hit := token.Group == groupName
			if !hit {
				for _, g := range groups {
					if g == groupName {
						hit = true
						break
					}
				}
			}
			if !hit {
				// LIKE 粗筛命中但无精确匹配：该分组名只是其他分组名的子串
				continue
			}
			refs = append(refs, groupTokenRef{
				Id:     token.Id,
				Name:   token.Name,
				UserId: token.UserId,
				Group:  token.Group,
				Groups: groups,
			})
		}
	}
	return refs, nil
}

// CountTokensReferencingGroup 返回引用该分组的令牌数（去重）。
// 供 rename 的 preview 与 execute 共用，保证两者口径一致。
func CountTokensReferencingGroup(groupName string) (int, error) {
	return countTokensReferencingGroupTx(model.DB, groupName)
}

// countTokensReferencingGroupTx 是 CountTokensReferencingGroup 的事务内版本。
func countTokensReferencingGroupTx(db *gorm.DB, groupName string) (int, error) {
	refs, err := scanTokensReferencingGroupTx(db, groupName)
	if err != nil {
		return 0, err
	}
	return len(refs), nil
}

// remainingGroupsAfterRemoval 返回从令牌分组列表中剔除 groupName 后的剩余项（保序去重）。
func remainingGroupsAfterRemoval(ref groupTokenRef, groupName string) []string {
	// group 列未被 groups 吸纳时视作首位，与 Token.NormalizeGroups 规则 1 一致
	ordered := ref.Groups
	if ref.Group != "" {
		found := false
		for _, g := range ordered {
			if g == ref.Group {
				found = true
				break
			}
		}
		if !found {
			ordered = append([]string{ref.Group}, ordered...)
		}
	}

	remaining := make([]string, 0, len(ordered))
	seen := make(map[string]bool, len(ordered))
	for _, g := range ordered {
		if g == "" || g == groupName || seen[g] {
			continue
		}
		seen[g] = true
		remaining = append(remaining, g)
	}
	return remaining
}

// classifyGroupImpact 判定单个令牌在该分组失效后落入哪个后果分桶。
//
// 两种 kind 的判定依据不同：
//   - delete 会级联摘项，剩余分组自动顶替首位，故只看剩余是否为空；
//   - unselect 不级联（可逆操作不应产生不可逆后果），groups 原样保留，
//     此时 token.group 若等于该分组，middleware/auth.go 的可用性校验会直接
//     403，请求走不到 channel_select 的多分组降级逻辑——即便后面还挂着
//     完好的分组也用不上。
func classifyGroupImpact(ref groupTokenRef, groupName string, kind GroupImpactKind) string {
	if kind == GroupImpactUnselect {
		if ref.Group == groupName {
			return GroupImpactBucketHeadBroken
		}
		return GroupImpactBucketRemainOthers
	}
	if len(remainingGroupsAfterRemoval(ref, groupName)) == 0 {
		return GroupImpactBucketBecomeEmpty
	}
	return GroupImpactBucketRemainOthers
}

// userGroupResolver 按 (group, tag) 缓存可用分组求值结果。
//
// Why 缓存：unselect 需要逐个令牌所有者求值，而大量令牌通常集中在少数
// (group, tag) 组合上；不缓存会退化为 N 次 GetUserUsableGroups。
type userGroupResolver struct {
	baseWithout map[string]string
	userInfo    map[int][2]string
	cache       map[[2]string]bool
	groupName   string
}

// newUnselectResolver 构造 unselect 场景的求值器：base 取「已移除 groupName」的快照。
func newUnselectResolver(groupName string, userIds []int) (*userGroupResolver, error) {
	base := setting.GetUserUsableGroupsCopy()
	delete(base, groupName)

	info, err := loadUserGroupAndTag(userIds)
	if err != nil {
		return nil, err
	}
	return &userGroupResolver{
		baseWithout: base,
		userInfo:    info,
		cache:       make(map[[2]string]bool),
		groupName:   groupName,
	}, nil
}

// stillUsable 判断移除后该用户是否仍能使用 groupName（即命中豁免路径）。
func (r *userGroupResolver) stillUsable(userId int) bool {
	gt, ok := r.userInfo[userId]
	if !ok {
		return false
	}
	if cached, hit := r.cache[gt]; hit {
		return cached
	}
	// baseWithout 会被 getUserUsableGroupsFrom 就地修改，每次传副本
	baseCopy := make(map[string]string, len(r.baseWithout))
	for k, v := range r.baseWithout {
		baseCopy[k] = v
	}
	usable := getUserUsableGroupsFrom(baseCopy, gt[0], gt[1])
	_, stillThere := usable[r.groupName]
	r.cache[gt] = stillThere
	return stillThere
}

// loadUserGroupAndTag 批量取用户的 group / tag，返回 map[userId][2]string{group, tag}。
func loadUserGroupAndTag(userIds []int) (map[int][2]string, error) {
	result := make(map[int][2]string, len(userIds))
	if len(userIds) == 0 {
		return result, nil
	}
	groupCol := model.GetGroupCol()
	var rows []struct {
		Id    int
		Group string
		Tag   string
	}
	err := model.DB.Model(&model.User{}).
		Select("id, "+groupCol+" as \"group\", tag").
		Where("id IN ?", userIds).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.Id] = [2]string{row.Group, row.Tag}
	}
	return result, nil
}

// loadUsernames 批量取用户名，仅用于 critical 明细展示。
func loadUsernames(userIds []int) map[int]string {
	result := make(map[int]string, len(userIds))
	if len(userIds) == 0 {
		return result
	}
	var rows []struct {
		Id       int
		Username string
	}
	if err := model.DB.Model(&model.User{}).
		Select("id, username").
		Where("id IN ?", userIds).
		Find(&rows).Error; err != nil {
		// 明细展示降级为空用户名，不影响统计正确性
		return result
	}
	for _, row := range rows {
		result[row.Id] = row.Username
	}
	return result
}

// AnalyzeGroupImpact 分析「分组 groupName 按 kind 方式失效」会影响哪些令牌与用户。
// 只读，不改任何状态。
func AnalyzeGroupImpact(groupName string, kind GroupImpactKind) (*GroupImpact, error) {
	groupName = strings.TrimSpace(groupName)
	impact := &GroupImpact{
		GroupName: groupName,
		Kind:      kind,
		Options:   make([]string, 0),
		Critical:  make([]GroupImpactToken, 0),
	}
	if groupName == "" {
		return impact, nil
	}

	refs, err := scanTokensReferencingGroup(groupName)
	if err != nil {
		return nil, err
	}

	var resolver *userGroupResolver
	if kind == GroupImpactUnselect {
		userIds := make([]int, 0, len(refs))
		seenUser := make(map[int]bool, len(refs))
		for _, ref := range refs {
			if !seenUser[ref.UserId] {
				seenUser[ref.UserId] = true
				userIds = append(userIds, ref.UserId)
			}
		}
		resolver, err = newUnselectResolver(groupName, userIds)
		if err != nil {
			return nil, err
		}
	}

	criticalRefs := make([]groupTokenRef, 0)
	criticalBuckets := make([]string, 0)

	for _, ref := range refs {
		// unselect：命中豁免路径的用户完全不受影响，不计入
		if kind == GroupImpactUnselect && resolver.stillUsable(ref.UserId) {
			continue
		}
		impact.Tokens++

		bucket := classifyGroupImpact(ref, groupName, kind)
		switch bucket {
		case GroupImpactBucketBecomeEmpty:
			impact.TokensBecomeEmpty++
		case GroupImpactBucketHeadBroken:
			impact.TokensHeadBroken++
		default:
			impact.TokensRemainOthers++
		}
		// become_empty / head_broken 两类后果重，需管理员逐条确认
		if bucket != GroupImpactBucketRemainOthers {
			criticalRefs = append(criticalRefs, ref)
			criticalBuckets = append(criticalBuckets, bucket)
		}
	}

	impact.CriticalTruncated = len(criticalRefs) > groupImpactCriticalLimit
	if impact.CriticalTruncated {
		criticalRefs = criticalRefs[:groupImpactCriticalLimit]
		criticalBuckets = criticalBuckets[:groupImpactCriticalLimit]
	}
	criticalUserIds := make([]int, 0, len(criticalRefs))
	seenCriticalUser := make(map[int]bool, len(criticalRefs))
	for _, ref := range criticalRefs {
		if !seenCriticalUser[ref.UserId] {
			seenCriticalUser[ref.UserId] = true
			criticalUserIds = append(criticalUserIds, ref.UserId)
		}
	}
	usernames := loadUsernames(criticalUserIds)
	for i, ref := range criticalRefs {
		impact.Critical = append(impact.Critical, GroupImpactToken{
			Id:       ref.Id,
			Name:     ref.Name,
			UserId:   ref.UserId,
			Username: usernames[ref.UserId],
			Bucket:   criticalBuckets[i],
		})
	}

	// users.group 命中：仅 delete 需要回落 default；unselect 下用户自身分组由
	// getUserUsableGroupsFrom 的兜底分支保证仍然可用，故不计入。
	if kind == GroupImpactDelete {
		var userCount int64
		if err := model.DB.Model(&model.User{}).
			Where(model.GetGroupCol()+" = ?", groupName).
			Count(&userCount).Error; err != nil {
			return nil, err
		}
		impact.Users = int(userCount)

		opts, err := previewDeleteOptionKeys(groupName)
		if err != nil {
			return nil, err
		}
		impact.Options = opts
	} else {
		impact.Options = append(impact.Options, "UserUsableGroups")
	}

	return impact, nil
}
