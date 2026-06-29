# 标签级联改名与删除保护 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为 TagUsableGroups 标签名增加引用完整性保护——改名时事务级联同步 `users.tag`，删除被引用标签时拦截提示，杜绝用户持有孤儿标签导致令牌不可用。

**Architecture:** 后端新增专用 tag 改名 API（`/api/tag/rename` + preview），完全复刻已有的 group rename 模式（[service/group_rename.go](../../../service/group_rename.go)）：事务内更新 `users.tag` 列 + `TagUsableGroups` 配置 key，提交后失效用户缓存。在 `UpdateOption` 保存 `TagUsableGroups` 入口增加删除拦截：对比新旧配置 key，若被移除的标签仍被用户引用则拒绝保存。前端在 classic 主题 `TagUsableGroupRules` 的每个标签卡片加改名入口，复用 `RenameGroupModal` 模式。

**Tech Stack:** Go 1.22 / GORM v2 / Gin（后端），React 18 + Semi Design（classic 前端），testify（测试）。跨库兼容 SQLite / MySQL / PostgreSQL。

---

## File Structure

**后端（新建/修改）：**
- `model/user.go` — 新增 `CountUsersByTags` / `RenameUserTag`（按 tag 查询与级联更新）
- `setting/tag_usable_groups.go` — 新增 `GetTagUsableGroupsRawJSON`（取当前配置 JSON 供 diff）
- `service/tag_rename.go`（新建）— tag 改名核心：校验、preview、事务级联
- `service/tag_guard.go`（新建）— 删除拦截：diff 新旧配置 + 引用计数校验
- `controller/tag.go`（新建）— `RenameTag` / `PreviewRenameTag` handler
- `controller/option.go` — `UpdateOption` 增加 `case "TagUsableGroups"` 删除拦截
- `router/api-router.go` — 注册 `/api/tag/rename` 与 `/api/tag/rename/preview`

**测试（新建）：**
- `service/tag_rename_test.go` — 改名校验、级联、preview 计数
- `service/tag_guard_test.go` — 删除拦截 diff 逻辑

**前端（修改，classic 主题）：**
- `web/classic/src/pages/Setting/Ratio/components/TagRenameModal.jsx`（新建）— 改名弹窗
- `web/classic/src/pages/Setting/Ratio/components/TagUsableGroupRules.jsx` — 标签卡片加改名按钮
- `web/classic/src/pages/Setting/Ratio/GroupRatioSettings.jsx` — 透传 onRenamed 刷新

**设计决策（关键约束）：**
- 保存整体配置只能看到新旧两个快照，无法区分"删除"与"改名"。因此改名走**专用 API**（明确 old→new，零歧义），与 group rename 一致。
- 保存配置时，消失的 key 一律按**删除**处理：被用户引用则拦截。
- 范围限定**只防新增**，不处理存量孤儿数据（用户已确认）。
- `reservedTagNames` = `{"default"}`（`default` 是保留标签，控制无标签用户，不可改名/删除时不拦截——它本就不对应任何 user.tag 值）。

---

## Task 1: 后端——按 tag 统计与级联更新用户

**Files:**
- Modify: `model/user.go`（在 `GetUserTag` 函数后，约 865 行后追加）
- Test: `service/tag_rename_test.go`（Task 3 统一建测试，本任务仅实现 model 方法）

- [ ] **Step 1: 在 model/user.go 追加 CountUsersByTags 与 RenameUserTag**

在 [model/user.go:865](../../../model/user.go#L865) `GetUserTag` 函数之后追加：

```go
// CountUsersByTags 统计每个 tag 当前被多少用户引用。
// 返回 map[tag]count，仅包含 count>0 的 tag。跨库兼容（纯 GORM）。
func CountUsersByTags(tags []string) (map[string]int64, error) {
	result := make(map[string]int64)
	if len(tags) == 0 {
		return result, nil
	}
	type row struct {
		Tag   string
		Total int64
	}
	var rows []row
	err := DB.Model(&User{}).
		Select("tag, count(*) as total").
		Where("tag IN ?", tags).
		Group("tag").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		result[r.Tag] = r.Total
	}
	return result, nil
}

// RenameUserTag 在给定事务内把 users.tag 从 oldTag 改为 newTag，返回受影响行数。
// 调用方负责事务管理与缓存失效。
func RenameUserTag(tx *gorm.DB, oldTag, newTag string) (int64, error) {
	res := tx.Model(&User{}).Where("tag = ?", oldTag).Update("tag", newTag)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}
```

确认 `model/user.go` 已 import `gorm.io/gorm`（已有，文件顶部使用 `DB *gorm.DB`）。

 **Step 2: 编译确认**

Run: `go build ./model/...`
Expected: 无错误。

- [ ] **Step 3: Commit**

```bash
git add model/user.go
git commit -m "feat(tag): add CountUsersByTags and RenameUserTag for tag referential integrity"
```

---

## Task 2: 后端——保存 TagUsableGroups 时的删除拦截

**Files:**
- Modify: `setting/tag_usable_groups.go`（追加 raw JSON getter）
- Create: `service/tag_guard.go`
- Test: `service/tag_guard_test.go`

- [ ] **Step 1: 在 setting/tag_usable_groups.go 追加当前配置 JSON getter**

在 [setting/tag_usable_groups.go:38](../../../setting/tag_usable_groups.go#L38) `GetTagUsableGroupKeys` 之后追加（复用已有 `TagUsableGroups2JSONString` 即可，无需新增——确认其返回当前内存配置 JSON）。本步骤无需改代码，仅在 Step 2 直接使用 `setting.TagUsableGroups2JSONString()`。

- [ ] **Step 2: 写失败测试 service/tag_guard_test.go**

```go
package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDiffRemovedTags(t *testing.T) {
	tests := []struct {
		name    string
		oldJSON string
		newJSON string
		want    []string
	}{
		{
			name:    "delete one tag",
			oldJSON: `{"tagA":{"g1":"d1"},"tagB":{"g2":"d2"}}`,
			newJSON: `{"tagB":{"g2":"d2"}}`,
			want:    []string{"tagA"},
		},
		{
			name:    "rename looks like delete+add",
			oldJSON: `{"tagA":{"g1":"d1"}}`,
			newJSON: `{"tagX":{"g1":"d1"}}`,
			want:    []string{"tagA"},
		},
		{
			name:    "no removal",
			oldJSON: `{"tagA":{"g1":"d1"}}`,
			newJSON: `{"tagA":{"g1":"d1"},"tagB":{"g2":"d2"}}`,
			want:    []string{},
		},
		{
			name:    "default never counted as removed",
			oldJSON: `{"default":{"g1":"d1"},"tagA":{"g1":"d1"}}`,
			newJSON: `{"tagA":{"g1":"d1"}}`,
			want:    []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := diffRemovedTags(tt.oldJSON, tt.newJSON)
			require.NoError(t, err)
			assert.ElementsMatch(t, tt.want, got)
		})
	}
}
```

- [ ] **Step 3: 运行测试确认失败**

Run: `go test ./service/ -run TestDiffRemovedTags -v`
Expected: FAIL，`undefined: diffRemovedTags`。

- [ ] **Step 4: 实现 service/tag_guard.go**

```go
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
func CheckTagUsableGroupsRemoval(newJSON string) error {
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
```

- [ ] **Step 5: 运行测试确认通过**

Run: `go test ./service/ -run TestDiffRemovedTags -v`
Expected: PASS（4 个子用例全过）。

- [ ] **Step 6: 在 controller/option.go 接入删除拦截**

在 [controller/option.go:333](../../../controller/option.go#L333) `case "console_setting.uptime_kuma_groups"` 块之后、`}` 关闭 switch 之前，追加新 case：

```go
	case "TagUsableGroups":
		err = service.CheckTagUsableGroupsRemoval(option.Value.(string))
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
```

确认 `controller/option.go` 已 import `service`（grep 确认；若无则加 `"github.com/QuantumNous/new-api/service"`）。

- [ ] **Step 7: 编译并提交**

Run: `go build ./...`
Expected: 无错误。

```bash
git add setting/tag_usable_groups.go service/tag_guard.go service/tag_guard_test.go controller/option.go
git commit -m "feat(tag): block deletion of in-use tag in TagUsableGroups save"
```

---

## Task 3: 后端——专用 tag 改名 API（核心级联）

**Files:**
- Create: `service/tag_rename.go`
- Test: `service/tag_rename_test.go`
- Modify: `controller/tag.go`（新建 handler，见 Task 4）

- [ ] **Step 1: 写失败测试 service/tag_rename_test.go**

```go
package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateTagRename(t *testing.T) {
	tests := []struct {
		name    string
		oldName string
		newName string
		wantErr bool
	}{
		{"normal", "tagA", "tagX", false},
		{"empty old", "", "tagX", true},
		{"empty new", "tagA", "", true},
		{"same", "tagA", "tagA", true},
		{"reserved old", "default", "tagX", true},
		{"reserved new", "tagA", "default", true},
		{"too long", "tagA", string(make([]byte, 65)), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateTagRename(tt.oldName, tt.newName)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./service/ -run TestValidateTagRename -v`
Expected: FAIL，`undefined: validateTagRename`。

- [ ] **Step 3: 实现 service/tag_rename.go**

复刻 group rename 模式（[service/group_rename.go](../../../service/group_rename.go)）。改名仅涉及两处：`users.tag` 列 + `TagUsableGroups` 配置顶层 key（用已有的 `renameNestedKey` 改写器，它同时改外层 tag key，见 [service/group_rename_options.go:67](../../../service/group_rename_options.go#L67)，但 tag 改名只需改外层 key——故用专门的 `renameTagTopKey`）。

```go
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

接续 `service/tag_rename.go`（同一文件，追加在 `renameTagTopKey` 之后）：

```go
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
			var opt model.Option
			keyCol := model.GetKeyCol()
			if err := tx.Where(keyCol+" = ?", "TagUsableGroups").First(&opt).Error; err == nil {
				if err := tx.Model(&model.Option{}).Where(keyCol+" = ?", "TagUsableGroups").Update("value", v).Error; err != nil {
					return err
				}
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
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./service/ -run TestValidateTagRename -v`
Expected: PASS（7 个子用例全过）。

- [ ] **Step 5: 编译确认**

Run: `go build ./service/...`
Expected: 无错误。注意：`UnmarshalJsonStr` 是 [common](../../../common) 已有函数（grep `func UnmarshalJsonStr` 确认签名为 `(str string, v any) error`）；若签名不符改用 `common.Unmarshal([]byte(str), v)`。

- [ ] **Step 6: Commit**

```bash
git add service/tag_rename.go service/tag_rename_test.go
git commit -m "feat(tag): add cascading tag rename service with users.tag sync"
```

---

## Task 4: 后端——tag 改名 controller 与路由

**Files:**
- Create: `controller/tag.go`
- Modify: `router/api-router.go:387-391`

- [ ] **Step 1: 创建 controller/tag.go**

复刻 [controller/group.go:78-130](../../../controller/group.go#L78-L130) 的 RenameGroup/PreviewRenameGroup 模式：

```go
package controller

import (
	"net/http"

	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// PreviewRenameTag GET /api/tag/rename/preview?old_name=&new_name=
func PreviewRenameTag(c *gin.Context) {
	oldName := c.Query("old_name")
	newName := c.Query("new_name")
	if oldName == "" || newName == "" {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "old_name 与 new_name 必填",
		})
		return
	}
	preview, err := service.PreviewRenameTag(oldName, newName)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    preview,
	})
}

// RenameTag POST /api/tag/rename  Body: {old_name, new_name, dry_run?}
func RenameTag(c *gin.Context) {
	var req struct {
		OldName string `json:"old_name"`
		NewName string `json:"new_name"`
		DryRun  bool   `json:"dry_run"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "参数解析失败：" + err.Error(),
		})
		return
	}
	res, err := service.RenameTag(req.OldName, req.NewName, req.DryRun)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    res,
	})
}
```

- [ ] **Step 2: 注册路由 router/api-router.go**

在 [router/api-router.go:390](../../../router/api-router.go#L390) `tagRoute.GET("/", controller.GetTagList)` 之后追加：

```go
			tagRoute.GET("/rename/preview", controller.PreviewRenameTag)
			tagRoute.POST("/rename", controller.RenameTag)
```

- [ ] **Step 3: 编译并提交**

Run: `go build ./...`
Expected: 无错误。

```bash
git add controller/tag.go router/api-router.go
git commit -m "feat(tag): add tag rename API endpoints"
```

---

## Task 5: 前端——classic 标签卡片改名入口

**Files:**
- Create: `web/classic/src/pages/Setting/Ratio/components/TagRenameModal.jsx`
- Modify: `web/classic/src/pages/Setting/Ratio/components/TagUsableGroupRules.jsx`
- Modify: `web/classic/src/pages/Setting/Ratio/GroupRatioSettings.jsx:207-212`

- [ ] **Step 1: 创建 TagRenameModal.jsx**

复刻 [RenameGroupModal.jsx](../../../web/classic/src/pages/Setting/Ratio/components/RenameGroupModal.jsx) 结构，简化为 tag 版（只展示受影响用户数）：

```jsx
import React, { useState, useEffect } from 'react';
import { Modal, Input, Spin, Typography, Banner } from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess } from '../../../../helpers';

const { Text } = Typography;
const RESERVED = ['default'];

export default function TagRenameModal({ visible, originalName, onClose, onSuccess }) {
  const { t } = useTranslation();
  const [newName, setNewName] = useState('');
  const [preview, setPreview] = useState(null);
  const [loading, setLoading] = useState(false);
  const [confirmLoading, setConfirmLoading] = useState(false);
  const [error, setError] = useState(null);

  useEffect(() => {
    if (!visible) {
      setNewName(''); setPreview(null); setError(null);
      setLoading(false); setConfirmLoading(false);
    }
  }, [visible]);

  const trimmed = (newName || '').trim();

  const validate = () => {
    if (!trimmed) return t('新标签名不能为空');
    if (trimmed === originalName) return t('新旧标签名不能同名');
    if (RESERVED.includes(trimmed)) return t('不能改为保留标签名（default）');
    if (trimmed.length > 64) return t('新标签名长度超过限制（最多 64 字符）');
    return null;
  };

  const handlePreview = async () => {
    const v = validate();
    if (v) { setError(v); setPreview(null); return; }
    setError(null); setLoading(true);
    try {
      const res = await API.get('/api/tag/rename/preview', {
        params: { old_name: originalName, new_name: trimmed },
      });
      if (!res?.data?.success) { showError(res?.data?.message || t('预检失败')); return; }
      setPreview(res.data.data);
    } catch (e) {
      showError(e.message);
    } finally { setLoading(false); }
  };

  const handleConfirm = async () => {
    const v = validate();
    if (v) { setError(v); return; }
    setConfirmLoading(true);
    try {
      const res = await API.post('/api/tag/rename', {
        old_name: originalName, new_name: trimmed,
      });
      if (!res?.data?.success) { showError(res?.data?.message || t('改名失败')); return; }
      showSuccess(t('标签改名成功'));
      onSuccess && onSuccess();
      onClose();
    } catch (e) {
      showError(e.message);
    } finally { setConfirmLoading(false); }
  };

  const conflict = preview?.new_conflict === true;

  return (
    <Modal
      title={t('标签改名')}
      visible={visible}
      onCancel={onClose}
      onOk={handleConfirm}
      okText={t('确认改名')}
      cancelText={t('取消')}
      okButtonProps={{ disabled: !preview || conflict, loading: confirmLoading }}
    >
      <Spin spinning={loading || confirmLoading}>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          <div>
            <Text strong>{t('原标签名')}</Text>
            <Input value={originalName} disabled style={{ marginTop: 4 }} />
          </div>
          <div>
            <Text strong>{t('新标签名')}</Text>
            <Input
              value={newName}
              onChange={(val) => { setNewName(val); setPreview(null); setError(null); }}
              onBlur={handlePreview}
              placeholder={t('输入新标签名')}
              style={{ marginTop: 4 }}
            />
            {error && (
              <div style={{ color: 'var(--semi-color-danger)', fontSize: 12, marginTop: 4 }}>
                {error}
              </div>
            )}
          </div>
          {conflict && (
            <Banner type='danger' description={t('新标签名已存在，请换一个名称')} />
          )}
          {preview && !conflict && (
            <Banner
              type='info'
              description={t('将同步更新 {{count}} 个用户的标签', { count: preview.affected_users })}
            />
          )}
        </div>
      </Spin>
    </Modal>
  );
}
```

- [ ] **Step 2: TagUsableGroupRules.jsx 加改名按钮**

修改 [TagUsableGroupRules.jsx](../../../web/classic/src/pages/Setting/Ratio/components/TagUsableGroupRules.jsx)。

2a. 顶部 import 增加 `IconEdit` 与弹窗组件。改 [第 12-16 行](../../../web/classic/src/pages/Setting/Ratio/components/TagUsableGroupRules.jsx#L12) 的图标 import：

```jsx
import {
  IconPlus,
  IconDelete,
  IconChevronDown,
  IconChevronUp,
  IconEdit,
} from '@douyinfe/semi-icons';
```

在 [第 17 行](../../../web/classic/src/pages/Setting/Ratio/components/TagUsableGroupRules.jsx#L17) `useTranslation` import 之后加：

```jsx
import TagRenameModal from './TagRenameModal';
```

2b. `TagSection` 组件签名（[第 60 行](../../../web/classic/src/pages/Setting/Ratio/components/TagUsableGroupRules.jsx#L60)）增加 `onRename` prop：

```jsx
function TagSection({ tagName, items, groupOptions, onUpdate, onRemove, onAdd, onRename, t }) {
```

2c. 在 `TagSection` 的删除 `Popconfirm`（[第 86-101 行](../../../web/classic/src/pages/Setting/Ratio/components/TagUsableGroupRules.jsx#L86)）之前插入改名按钮。即把第 86 行 `<Popconfirm` 改为先放一个改名按钮再放 Popconfirm，用一个 flex 容器包裹：

```jsx
        <div className='flex items-center gap-1' onClick={(e) => e.stopPropagation()}>
          <Button
            icon={<IconEdit />}
            theme='borderless'
            size='small'
            onClick={(e) => { e.stopPropagation(); onRename(tagName); }}
          />
          <Popconfirm
            title={t('确定删除该标签下所有分组规则？')}
            onConfirm={(e) => {
              e.stopPropagation();
              items.forEach((item) => onRemove(item._id));
            }}
            position='topRight'
          >
            <Button
              icon={<IconDelete />}
              type='danger'
              theme='borderless'
              size='small'
              onClick={(e) => e.stopPropagation()}
            />
          </Popconfirm>
        </div>
```

（替换原第 86-101 行的单独 `<Popconfirm>...</Popconfirm>` 块。）

2d. 主组件 `TagUsableGroupRules`（[第 147 行](../../../web/classic/src/pages/Setting/Ratio/components/TagUsableGroupRules.jsx#L147)）增加改名弹窗状态与回调。在 `const [newTagName, setNewTagName] = useState('');`（[第 150 行](../../../web/classic/src/pages/Setting/Ratio/components/TagUsableGroupRules.jsx#L150)）之后加：

```jsx
  const [renameTarget, setRenameTarget] = useState(null);
```

并接收 `onRenamed` prop（用于改名成功后刷新父组件配置）。把组件签名改为：

```jsx
export default function TagUsableGroupRules({ value, groupNames = [], onChange, onRenamed }) {
```

2e. 在 `grouped` 渲染的 `<TagSection ... />`（[第 206-215 行](../../../web/classic/src/pages/Setting/Ratio/components/TagUsableGroupRules.jsx#L206)）增加 `onRename` prop：

```jsx
        <TagSection
          key={group.name}
          tagName={group.name}
          items={group.items}
          groupOptions={groupOptions}
          onUpdate={updateRule}
          onRemove={removeRule}
          onAdd={addRuleToTag}
          onRename={(name) => setRenameTarget(name)}
          t={t}
        />
```

2f. 在主组件 return 的最外层 `<div className='space-y-2'>` 内末尾（[第 229 行](../../../web/classic/src/pages/Setting/Ratio/components/TagUsableGroupRules.jsx#L229) 的 `添加标签` 按钮容器之后）加弹窗：

```jsx
      <TagRenameModal
        visible={!!renameTarget}
        originalName={renameTarget || ''}
        onClose={() => setRenameTarget(null)}
        onSuccess={() => { setRenameTarget(null); onRenamed && onRenamed(); }}
      />
```

- [ ] **Step 3: GroupRatioSettings.jsx 透传 onRenamed**

修改 [GroupRatioSettings.jsx:207-212](../../../web/classic/src/pages/Setting/Ratio/GroupRatioSettings.jsx#L207) 的 `<TagUsableGroupRules>`，增加 `onRenamed` 触发父级刷新（与同文件 `GroupTable` 的 `onRenamed={() => props.refresh && props.refresh()}` 一致）：

```jsx
        <TagUsableGroupRules
          key={`tug_${dv}`}
          value={inputs.TagUsableGroups}
          groupNames={groupNames}
          onChange={handleTagUsableGroupsChange}
          onRenamed={() => props.refresh && props.refresh()}
        />
```

- [ ] **Step 4: 前端构建确认**

Run: `cd web/classic && bun run build 2>&1 | tail -5`（若项目用 npm 则 `npm run build`；先 `grep packageManager web/package.json` 或看 `bun.lock` 确认——本仓有 `bun.lock`，用 bun）
Expected: 构建成功，无语法/import 错误。

- [ ] **Step 5: Commit**

```bash
git add web/classic/src/pages/Setting/Ratio/components/TagRenameModal.jsx web/classic/src/pages/Setting/Ratio/components/TagUsableGroupRules.jsx web/classic/src/pages/Setting/Ratio/GroupRatioSettings.jsx
git commit -m "feat(tag): add tag rename entry to classic TagUsableGroupRules"
```

---

## Task 6: 集成验证与手动测试

**Files:** 无新增，端到端验证。

- [ ] **Step 1: 后端全量测试**

Run: `go test ./service/... ./model/... -run "Tag" -v`
Expected: 全部 PASS。

- [ ] **Step 2: 全项目编译**

Run: `go build ./...`
Expected: 无错误。

- [ ] **Step 3: 手动验证清单（需运行实例 + DB）**

记录以下场景结果（无法自动化，需 reviewer 人工或在有 DB 的环境执行）：

1. **删除拦截**：给某用户设 `tag=tagA`，在「标签可用分组」删除 `tagA` 并保存 → 应被拒绝，提示"标签 tagA（1 个用户）仍被使用"。
2. **删除放行**：把该用户 tag 改回空，再删 `tagA` → 应成功保存。
3. **改名级联**：用户 `tag=tagB`，点 `tagB` 卡片改名按钮 → preview 显示"将同步更新 1 个用户" → 确认 → DB 中该用户 `tag` 变为新名，配置 key 同步，编辑用户界面正确回显新标签（非「无标签」）。
4. **令牌可用性**：改名后该用户原本依赖 tagB 才可见的分组令牌请求 → 不再返回「无权访问 X 分组」。
5. **冲突保护**：改名为已存在标签名 → preview 报冲突，确认按钮禁用。

- [ ] **Step 4: 最终提交（如有遗漏修正）**

```bash
git add -A
git commit -m "test(tag): integration verification for tag rename and deletion guard"
```

---

## Self-Review

**Spec coverage：**
- 改名级联 users.tag → Task 1（RenameUserTag）+ Task 3（RenameTag 事务）✓
- 删除拦截 → Task 2（CheckTagUsableGroupsRemoval + option.go 接入）✓
- 专用改名 API（与 group 一致）→ Task 3 + Task 4 ✓
- 前端改名入口 → Task 5 ✓
- 只防新增、不处理存量 → 无存量清理任务，符合约定 ✓
- 缓存失效（UserBase.Tag）→ Task 3 RenameTag 内 `RedisDelKeysByPattern("user:*")` ✓

**类型一致性：**
- `RenameTagResult{Users, OptionUpdate}` / `RenameTagPreview{OldName,NewName,NameValid,NewConflict,AffectedUsers}` 后端定义与前端 `preview.affected_users` / `preview.new_conflict` JSON tag 对应 ✓
- `validateTagRename` / `diffRemovedTags` / `CheckTagUsableGroupsRemoval` / `RenameTag` / `PreviewRenameTag` 跨任务引用名一致 ✓
- `reservedTagNames`（service 包级，tag_guard.go 定义）被 tag_rename.go 复用——同包 ✓

**已知风险与缓解：**
- 无 Redis 时缓存失效跳过——本地缓存依赖请求时重查 DB，tag 改名后 DB 已更新，正确。
- `renameTagTopKey` 与删除拦截的 diff 都只看顶层 key，语义一致。
- 二次伤害点 [model/user.go:537](../../../model/user.go#L537) `Edit()` 仍会按界面值覆写 tag——本方案通过"改名同步 + 界面正确回显"消除诱因（界面不再误显示「无标签」），不改 Edit 逻辑（范围控制）。

