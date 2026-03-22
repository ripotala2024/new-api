# 令牌分组（Token Group）实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 在单个用户账号内实现令牌分组管理，使同一分组内的多个令牌共享额度上限和模型访问权限。

**Architecture:** 新增 `TokenGroup` 数据模型作为一等实体，Token 通过 `TokenGroupId` 外键关联。中间件层将分组的额度和模型权限"投影"到现有 context key 上，最小化下游改动。前端在现有 Token 页面增加 Tab 切换。

**Tech Stack:** Go 1.22+, Gin, GORM v2, Redis, React 18, Semi Design UI, i18next

---

## Task 1: 新增 TokenGroup 数据模型

**Files:**
- Create: `model/token_group.go`
- Modify: `model/main.go:258-283` (AutoMigrate)

**Step 1: 创建 `model/token_group.go`**

```go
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
// GetAllTokenGroupsByUserId 获取用户的所有令牌分组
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

// GetTokenGroupById 获取单个令牌分组
func GetTokenGroupById(id int) (*TokenGroup, error) {
	var group TokenGroup
	err := DB.First(&group, "id = ?", id).Error
	return &group, err
}

// GetTokenGroupByIds 获取指定用户的指定分组
func GetTokenGroupByIds(id int, userId int) (*TokenGroup, error) {
	var group TokenGroup
	err := DB.First(&group, "id = ? AND user_id = ?", id, userId).Error
	return &group, err
}

// GetUserTokenGroupsQuotaSum 获取用户所有分组的额度上限之和
func GetUserTokenGroupsQuotaSum(userId int, excludeId int) (int, error) {
	var sum int
	query := DB.Model(&TokenGroup{}).Where("user_id = ?", userId)
	if excludeId > 0 {
		query = query.Where("id != ?", excludeId)
	}
	err := query.Select("COALESCE(SUM(quota_limit), 0)").Scan(&sum).Error
	return sum, err
}

// GetTokensByGroupId 获取分组下的所有 Token
func GetTokensByGroupId(groupId int, userId int) ([]*Token, error) {
	var tokens []*Token
	err := DB.Where("token_group_id = ? AND user_id = ?", groupId, userId).Find(&tokens).Error
	return tokens, err
}

// CountTokensByGroupId 统计分组下的 Token 数量
func CountTokensByGroupId(groupId int) (int64, error) {
	var count int64
	err := DB.Model(&Token{}).Where("token_group_id = ?", groupId).Count(&count).Error
	return count, err
}

// UnlinkTokensFromGroup 将分组下所有 Token 的 TokenGroupId 置 0
func UnlinkTokensFromGroup(groupId int) error {
	return DB.Model(&Token{}).Where("token_group_id = ?", groupId).Update("token_group_id", 0).Error
}

// UpdateTokenGroupUsedQuota 原子更新分组已用额度
func UpdateTokenGroupUsedQuota(groupId int, delta int) error {
	return DB.Model(&TokenGroup{}).Where("id = ?", groupId).
		Update("used_quota", gorm.Expr("used_quota + ?", delta)).Error
}

// RecalcTokenGroupUsedQuota 从组内 Token 聚合重算分组 UsedQuota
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
	// 先解除关联
	if err := UnlinkTokensFromGroup(tg.Id); err != nil {
		return err
	}
	return DB.Delete(tg).Error
}

// GetAllTokenGroups 管理员获取所有分组（支持按用户筛选）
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
```

**Step 2: 在 `model/main.go` 的 AutoMigrate 中添加 `&TokenGroup{}`**

在 `model/main.go:282` 的 `&UserOAuthBinding{},` 后添加：
```go
		&TokenGroup{},
```

**Step 3: 运行编译验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 编译成功

**Step 4: Commit**

```bash
git add model/token_group.go model/main.go
git commit -m "feat(token-group): add TokenGroup data model and auto-migration"
```

---

## Task 2: Token 表新增 TokenGroupId 字段

**Files:**
- Modify: `model/token.go:14-32` (Token struct)
- Modify: `model/token.go:295-309` (Token.Update method)

**Step 1: 在 Token struct 中添加 TokenGroupId 字段**

在 `model/token.go` 的 Token struct 中，`CrossGroupRetry` 字段后添加：
```go
	TokenGroupId    int    `json:"token_group_id" gorm:"type:int;default:0;index"`
```

**Step 2: 在 Token.Update() 的 Select 列表中添加 `token_group_id`**

修改 `model/token.go:306`，在 Select 列表末尾添加 `"token_group_id"`：
```go
	err = DB.Model(token).Select("name", "status", "expired_time", "remain_quota", "unlimited_quota",
		"model_limits_enabled", "model_limits", "allow_ips", "group", "cross_group_retry", "token_group_id").Updates(token).Error
```

**Step 3: 运行编译验证**

Run: `go build ./...`
Expected: 编译成功

**Step 4: Commit**

```bash
git add model/token.go
git commit -m "feat(token-group): add TokenGroupId field to Token model"
```

---

## Task 3: TokenGroup 缓存层与 BatchUpdate

**Files:**
- Create: `model/token_group_cache.go`
- Modify: `model/utils.go:14-21` (BatchUpdateType 常量)
- Modify: `model/utils.go:77-97` (batchUpdate switch)

**Step 1: 创建 `model/token_group_cache.go`**

```go
package model

import (
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
)

func cacheGetTokenGroup(id int) (*TokenGroup, error) {
	if !common.RedisEnabled {
		return nil, fmt.Errorf("redis is not enabled")
	}
	var group TokenGroup
	err := common.RedisHGetObj(fmt.Sprintf("token_group:%d", id), &group)
	if err != nil {
		return nil, err
	}
	return &group, nil
}

func cacheSetTokenGroup(group TokenGroup) error {
	return common.RedisHSetObj(fmt.Sprintf("token_group:%d", group.Id), &group, time.Duration(common.RedisKeyCacheSeconds())*time.Second)
}

func cacheDeleteTokenGroup(id int) error {
	return common.RedisDelKey(fmt.Sprintf("token_group:%d", id))
}

func cacheIncrTokenGroupUsedQuota(id int, increment int64) error {
	return common.RedisHIncrBy(fmt.Sprintf("token_group:%d", id), "used_quota", increment)
}

// GetTokenGroupCache 从缓存获取 TokenGroup，缓存未命中则查 DB 并回填
func GetTokenGroupCache(id int) (*TokenGroup, error) {
	if common.RedisEnabled {
		group, err := cacheGetTokenGroup(id)
		if err == nil {
			return group, nil
		}
	}
	group, err := GetTokenGroupById(id)
	if err != nil {
		return nil, err
	}
	if common.RedisEnabled {
		_ = cacheSetTokenGroup(*group)
	}
	return group, nil
}
```

**Step 2: 在 `model/utils.go` 添加 BatchUpdateType**

在 `BatchUpdateTypeRequestCount` 后、`BatchUpdateTypeCount` 前添加：
```go
	BatchUpdateTypeTokenGroupUsedQuota
```

**Step 3: 在 `model/utils.go` 的 batchUpdate switch 中添加 case**

在 `case BatchUpdateTypeChannelUsedQuota:` 块后添加：
```go
			case BatchUpdateTypeTokenGroupUsedQuota:
				err := UpdateTokenGroupUsedQuota(key, value)
				if err != nil {
					common.SysLog("failed to batch update token group used quota: " + err.Error())
				}
```

**Step 4: 运行编译验证**

Run: `go build ./...`
Expected: 编译成功

**Step 5: Commit**

```bash
git add model/token_group_cache.go model/utils.go
git commit -m "feat(token-group): add TokenGroup cache layer and batch update support"
```

---

## Task 4: TokenGroup i18n 消息 Key

**Files:**
- Modify: `i18n/keys.go` (添加 token group 相关 key)
- Modify: `i18n/locales/en.toml` (英文翻译)
- Modify: `i18n/locales/zh.toml` (中文翻译)

**Step 1: 在 `i18n/keys.go` 添加 key 常量**

在 `MsgTokenDbError` 后添加：
```go
	// Token Group
	MsgTokenGroupNameTooLong       = "token_group.name_too_long"
	MsgTokenGroupNotFound          = "token_group.not_found"
	MsgTokenGroupQuotaExceedUser   = "token_group.quota_exceed_user"
	MsgTokenGroupQuotaNegative     = "token_group.quota_negative"
	MsgTokenGroupDisabled          = "token_group.disabled"
	MsgTokenGroupQuotaExhausted    = "token_group.quota_exhausted"
	MsgTokenGroupNameDuplicate     = "token_group.name_duplicate"
	MsgTokenGroupDeleteFailed      = "token_group.delete_failed"
```

**Step 2: 在 en.toml 和 zh.toml 中添加对应翻译**

en.toml:
```toml
[token_group.name_too_long]
other = "Token group name is too long (max 100 characters)"
[token_group.not_found]
other = "Token group not found"
[token_group.quota_exceed_user]
other = "Total group quota exceeds user quota"
[token_group.quota_negative]
other = "Token group quota cannot be negative"
[token_group.disabled]
other = "Token group is disabled"
[token_group.quota_exhausted]
other = "Token group quota exhausted"
[token_group.name_duplicate]
other = "Token group name already exists"
[token_group.delete_failed]
other = "Failed to delete token group"
```

zh.toml:
```toml
[token_group.name_too_long]
other = "令牌分组名称过长（最多100个字符）"
[token_group.not_found]
other = "令牌分组不存在"
[token_group.quota_exceed_user]
other = "分组额度总和超出用户总额度"
[token_group.quota_negative]
other = "令牌分组额度不能为负数"
[token_group.disabled]
other = "令牌分组已禁用"
[token_group.quota_exhausted]
other = "令牌分组额度已用尽"
[token_group.name_duplicate]
other = "令牌分组名称已存在"
[token_group.delete_failed]
other = "删除令牌分组失败"
```

**Step 3: Commit**

```bash
git add i18n/
git commit -m "feat(token-group): add i18n message keys for token group"
```

---
<!-- PLAN_APPEND_2 -->

## Task 5: TokenGroup Controller（CRUD API）

**Files:**
- Create: `controller/token_group.go`

**Step 1: 创建 `controller/token_group.go`**

实现以下 handler 函数，遵循 `controller/token.go` 的模式：

- `GetTokenGroups(c *gin.Context)` — 获取当前用户的分组列表（分页）
- `CreateTokenGroup(c *gin.Context)` — 创建分组，校验：名称长度 ≤ 100、额度 ≥ 0、所有分组 QuotaLimit 之和 ≤ 用户 Quota、名称唯一
- `UpdateTokenGroup(c *gin.Context)` — 更新分组，同样校验额度约束
- `DeleteTokenGroup(c *gin.Context)` — 删除分组，调用 `tg.Delete()`（内部已处理解除关联）
- `GetTokenGroupTokens(c *gin.Context)` — 获取分组下的 Token 列表
- `UpdateTokenGroupTokens(c *gin.Context)` — 批量设置 Token 归属分组（添加/移除），更新分组 UsedQuota
- `GetAllTokenGroupsAdmin(c *gin.Context)` — 管理员查看所有分组

关键业务逻辑：
```go
// CreateTokenGroup 中的额度校验
func CreateTokenGroup(c *gin.Context) {
    userId := c.GetInt("id")
    var tg model.TokenGroup
    if err := c.ShouldBindJSON(&tg); err != nil {
        common.ApiError(c, err)
        return
    }
    if len(tg.Name) > 100 {
        common.ApiErrorI18n(c, i18n.MsgTokenGroupNameTooLong)
        return
    }
    if tg.QuotaLimit < 0 {
        common.ApiErrorI18n(c, i18n.MsgTokenGroupQuotaNegative)
        return
    }
    // 校验额度总和
    existingSum, err := model.GetUserTokenGroupsQuotaSum(userId, 0)
    if err != nil {
        common.ApiError(c, err)
        return
    }
    userQuota, err := model.GetUserQuota(userId, true)
    if err != nil {
        common.ApiError(c, err)
        return
    }
    if existingSum+tg.QuotaLimit > userQuota {
        common.ApiErrorI18n(c, i18n.MsgTokenGroupQuotaExceedUser)
        return
    }
    tg.UserId = userId
    if err := tg.Insert(); err != nil {
        if strings.Contains(err.Error(), "UNIQUE") || strings.Contains(err.Error(), "Duplicate") {
            common.ApiErrorI18n(c, i18n.MsgTokenGroupNameDuplicate)
            return
        }
        common.ApiError(c, err)
        return
    }
    common.ApiSuccess(c, tg)
}
```

**Step 2: 运行编译验证**

Run: `go build ./...`
Expected: 编译成功

**Step 3: Commit**

```bash
git add controller/token_group.go
git commit -m "feat(token-group): add TokenGroup CRUD controller"
```

---

## Task 6: 注册 TokenGroup 路由

**Files:**
- Modify: `router/api-router.go:245-256` (在 tokenRoute 后添加)

**Step 1: 在 `router/api-router.go` 的 tokenRoute 块后添加 tokenGroupRoute**

在 `tokenRoute` 块（约 line 256）后添加：
```go
		tokenGroupRoute := apiRouter.Group("/token-group")
		tokenGroupRoute.Use(middleware.UserAuth())
		{
			tokenGroupRoute.GET("/", controller.GetTokenGroups)
			tokenGroupRoute.POST("/", controller.CreateTokenGroup)
			tokenGroupRoute.PUT("/", controller.UpdateTokenGroup)
			tokenGroupRoute.DELETE("/:id", controller.DeleteTokenGroup)
			tokenGroupRoute.GET("/:id/tokens", controller.GetTokenGroupTokens)
			tokenGroupRoute.PUT("/:id/tokens", controller.UpdateTokenGroupTokens)
		}
		tokenGroupAdminRoute := apiRouter.Group("/token-group")
		tokenGroupAdminRoute.Use(middleware.AdminAuth())
		{
			tokenGroupAdminRoute.GET("/all", controller.GetAllTokenGroupsAdmin)
		}
```

**Step 2: 修改 Token 的 AddToken 和 UpdateToken 支持 token_group_id**

在 `controller/token.go` 的 `AddToken` 函数中，`cleanToken` 构造时添加：
```go
		TokenGroupId:       token.TokenGroupId,
```

在 `UpdateToken` 函数的 `else` 分支中添加：
```go
		cleanToken.TokenGroupId = token.TokenGroupId
```

**Step 3: 运行编译验证**

Run: `go build ./...`
Expected: 编译成功

**Step 4: Commit**

```bash
git add router/api-router.go controller/token.go
git commit -m "feat(token-group): register token group routes and update token endpoints"
```

---

## Task 7: 中间件改动 — 额度检查与模型权限交集

**Files:**
- Modify: `middleware/auth.go:372-402` (SetupContextForToken)
- Modify: `constant/context_key.go` (添加 ContextKeyTokenGroupId)

**Step 1: 在 `constant/context_key.go` 添加 context key**

在 `ContextKeyTokenCrossGroupRetry` 后添加：
```go
	ContextKeyTokenGroupId ContextKey = "token_group_id"
```

**Step 2: 修改 `middleware/auth.go` 的 `SetupContextForToken`**

在现有的 `token_model_limit` 设置逻辑后（约 line 389 后），添加分组检查逻辑：

```go
	// Token Group 额度和模型权限检查
	if token.TokenGroupId > 0 {
		tokenGroup, err := model.GetTokenGroupCache(token.TokenGroupId)
		if err != nil {
			abortWithOpenAiMessage(c, http.StatusInternalServerError, "获取令牌分组信息失败")
			return fmt.Errorf("获取令牌分组信息失败: %w", err)
		}
		if tokenGroup.Status != common.TokenStatusEnabled {
			abortWithOpenAiMessage(c, http.StatusForbidden, i18n.T(c, i18n.MsgTokenGroupDisabled))
			return fmt.Errorf("令牌分组已禁用")
		}
		// 额度检查：分组已用 < 分组上限
		if tokenGroup.UsedQuota >= tokenGroup.QuotaLimit {
			abortWithOpenAiMessage(c, http.StatusForbidden, i18n.T(c, i18n.MsgTokenGroupQuotaExhausted))
			return fmt.Errorf("令牌分组额度已用尽")
		}
		// 覆盖 token_quota 为分组剩余额度
		c.Set("token_unlimited_quota", false)
		c.Set("token_quota", tokenGroup.QuotaLimit-tokenGroup.UsedQuota)

		// 模型权限交集
		if tokenGroup.ModelLimitsEnabled {
			groupModels := tokenGroup.GetModelLimitsMap()
			tokenModelLimitEnabled := token.ModelLimitsEnabled
			if tokenModelLimitEnabled {
				// 交集
				tokenModels := token.GetModelLimitsMap()
				intersected := make(map[string]bool)
				for m := range groupModels {
					if tokenModels[m] {
						intersected[m] = true
					}
				}
				c.Set("token_model_limit_enabled", true)
				c.Set("token_model_limit", intersected)
			} else {
				c.Set("token_model_limit_enabled", true)
				c.Set("token_model_limit", groupModels)
			}
		}
		// 注意：如果分组未启用模型限制，保持 Token 自身的模型限制（已在上方设置）

		common.SetContextKey(c, constant.ContextKeyTokenGroupId, tokenGroup.Id)
	}
```

**Step 3: 运行编译验证**

Run: `go build ./...`
Expected: 编译成功

**Step 4: Commit**

```bash
git add middleware/auth.go constant/context_key.go
git commit -m "feat(token-group): add group quota check and model permission intersection in auth middleware"
```

---

## Task 8: 扣费逻辑改动 — PostConsumeQuota 增加分组维度

**Files:**
- Modify: `service/quota.go:469-513` (PostConsumeQuota)
- Modify: `relay/common/relay_info.go` (RelayInfo 添加 TokenGroupId)

**Step 1: 在 RelayInfo 中添加 TokenGroupId**

在 `relay/common/relay_info.go` 的 RelayInfo struct 中，`TokenUnlimited` 后添加：
```go
	TokenGroupId      int
```

在 `NewRelayInfo` 函数中添加：
```go
		TokenGroupId:   common.GetContextKeyInt(c, constant.ContextKeyTokenGroupId),
```

**Step 2: 修改 `service/quota.go` 的 `PostConsumeQuota`**

在 Token 额度扣减逻辑后（约 line 503 后），添加分组额度更新：
```go
	// 更新令牌分组已用额度
	if relayInfo.TokenGroupId > 0 {
		if common.BatchUpdateEnabled {
			model.AddTokenGroupBatchUpdate(relayInfo.TokenGroupId, quota)
		} else {
			if err := model.UpdateTokenGroupUsedQuota(relayInfo.TokenGroupId, quota); err != nil {
				common.SysLog(fmt.Sprintf("failed to update token group used quota: %s", err.Error()))
			}
		}
		if common.RedisEnabled {
			_ = model.CacheIncrTokenGroupUsedQuota(relayInfo.TokenGroupId, int64(quota))
		}
	}
```

注意：需要在 `model/token_group_cache.go` 中导出 `CacheIncrTokenGroupUsedQuota`，以及在 `model/utils.go` 中添加 `AddTokenGroupBatchUpdate` 辅助函数：
```go
func AddTokenGroupBatchUpdate(id int, quota int) {
	addNewRecord(BatchUpdateTypeTokenGroupUsedQuota, id, quota)
}
```

**Step 3: 同样修改 `PreConsumeTokenQuota`**

在 `service/quota.go:445-467` 的 `PreConsumeTokenQuota` 中，当 Token 属于分组时，跳过 Token 自身的 RemainQuota 检查（因为分组模式下由中间件层已检查分组额度）：

```go
func PreConsumeTokenQuota(relayInfo *relaycommon.RelayInfo, quota int) error {
	if quota < 0 {
		return errors.New("quota 不能为负数！")
	}
	if relayInfo.IsPlayground {
		return nil
	}
	token, err := model.GetTokenByKey(relayInfo.TokenKey, false)
	if err != nil {
		return err
	}
	// 分组模式下跳过 Token 自身的 RemainQuota 检查
	if token.TokenGroupId == 0 && !relayInfo.TokenUnlimited && token.RemainQuota < quota {
		return fmt.Errorf("token quota is not enough, token remain quota: %s, need quota: %s", logger.FormatQuota(token.RemainQuota), logger.FormatQuota(quota))
	}
	if token.TokenGroupId == 0 {
		err = model.DecreaseTokenQuota(relayInfo.TokenId, relayInfo.TokenKey, quota)
		if err != nil {
			return err
		}
	}
	return nil
}
```

**Step 4: 运行编译验证**

Run: `go build ./...`
Expected: 编译成功

**Step 5: Commit**

```bash
git add service/quota.go relay/common/relay_info.go model/token_group_cache.go model/utils.go
git commit -m "feat(token-group): add token group quota tracking in billing flow"
```

---

## Task 9: 前端 — 令牌分组 Tab 和管理界面

**Files:**
- Create: `web/src/components/table/token-groups/index.jsx`
- Create: `web/src/components/table/token-groups/TokenGroupsTable.jsx`
- Create: `web/src/components/table/token-groups/modals/EditTokenGroupModal.jsx`
- Create: `web/src/components/table/token-groups/modals/ManageTokensModal.jsx`
- Modify: `web/src/pages/Token/index.jsx` (添加 Tab 切换)
- Modify: `web/src/components/table/tokens/modals/EditTokenModal.jsx` (添加分组选择)
- Modify: `web/src/components/table/tokens/TokensColumnDefs.jsx` (添加分组列)
- Modify: `web/src/i18n/locales/zh.json` (添加前端翻译)
- Modify: `web/src/i18n/locales/en.json` (添加前端翻译)

**Step 1: 修改 Token 页面添加 Tab 切换**

修改 `web/src/pages/Token/index.jsx`：
```jsx
import React, { useState } from 'react';
import { Tabs, TabPane } from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import TokensTable from '../../components/table/tokens';
import TokenGroupsTable from '../../components/table/token-groups';

const Token = () => {
  const { t } = useTranslation();
  return (
    <div className='mt-[60px] px-2'>
      <Tabs type='line'>
        <TabPane tab={t('令牌列表')} itemKey='tokens'>
          <TokensTable />
        </TabPane>
        <TabPane tab={t('令牌分组')} itemKey='token-groups'>
          <TokenGroupsTable />
        </TabPane>
      </Tabs>
    </div>
  );
};

export default Token;
```

**Step 2: 创建 TokenGroupsTable 组件**

创建 `web/src/components/table/token-groups/index.jsx` 和 `TokenGroupsTable.jsx`，使用 Semi Design 的 Table 组件，包含：
- 分组列表表格（名称、额度上限、已用额度、使用率进度条、模型限制、状态、Token 数量、操作）
- 创建/编辑分组弹窗
- 管理 Token 弹窗（穿梭框）

API 调用：
```js
// 获取分组列表
GET /api/token-group/?p=1&page_size=10

// 创建分组
POST /api/token-group/
{ name, quota_limit, model_limits_enabled, model_limits, status }

// 更新分组
PUT /api/token-group/
{ id, name, quota_limit, model_limits_enabled, model_limits, status }

// 删除分组
DELETE /api/token-group/:id

// 获取分组下的 Token
GET /api/token-group/:id/tokens

// 批量设置 Token 归属
PUT /api/token-group/:id/tokens
{ token_ids: [1, 2, 3] }
```

**Step 3: 修改 EditTokenModal 添加分组选择**

在 `web/src/components/table/tokens/modals/EditTokenModal.jsx` 中添加"所属分组"下拉选择。当 Token 属于分组时，额度相关字段显示为只读。

**Step 4: 修改 TokensColumnDefs 添加分组列**

在 `web/src/components/table/tokens/TokensColumnDefs.jsx` 中添加"所属分组"列。

**Step 5: 添加前端 i18n 翻译**

在 `web/src/i18n/locales/zh.json` 和 `en.json` 中添加：
```json
{
  "令牌列表": "Token List" / "令牌列表",
  "令牌分组": "Token Groups" / "令牌分组",
  "分组名称": "Group Name" / "分组名称",
  "额度上限": "Quota Limit" / "额度上限",
  "已用额度": "Used Quota" / "已用额度",
  "使用率": "Usage" / "使用率",
  "模型限制": "Model Limits" / "模型限制",
  "Token数量": "Token Count" / "Token数量",
  "管理Token": "Manage Tokens" / "管理Token",
  "创建分组": "Create Group" / "创建分组",
  "编辑分组": "Edit Group" / "编辑分组",
  "由分组控制": "Controlled by group" / "由分组控制",
  "所属分组": "Token Group" / "所属分组",
  "未分组": "Ungrouped" / "未分组",
  "可分配额度": "Available Quota" / "可分配额度"
}
```

**Step 6: 运行前端构建验证**

Run: `cd web && bun run build`
Expected: 构建成功

**Step 7: Commit**

```bash
git add web/
git commit -m "feat(token-group): add frontend token group management UI"
```

---

## Task 10: Token 删除时更新分组 UsedQuota

**Files:**
- Modify: `model/token.go:326-339` (Token.Delete)
- Modify: `model/token.go:452-483` (BatchDeleteTokens)

**Step 1: 修改 Token.Delete()**

在 `model/token.go` 的 `Token.Delete()` 方法中，删除前检查是否属于分组，如果是则减少分组 UsedQuota：

```go
func (token *Token) Delete() (err error) {
	// 如果属于分组，减少分组 UsedQuota
	if token.TokenGroupId > 0 && token.UsedQuota > 0 {
		_ = UpdateTokenGroupUsedQuota(token.TokenGroupId, -token.UsedQuota)
		if common.RedisEnabled {
			_ = cacheIncrTokenGroupUsedQuota(token.TokenGroupId, -int64(token.UsedQuota))
		}
	}
	defer func() {
		if shouldUpdateRedis(true, err) {
			gopool.Go(func() {
				err := cacheDeleteToken(token.Key)
				if err != nil {
					common.SysLog("failed to delete token cache: " + err.Error())
				}
			})
		}
	}()
	err = DB.Delete(token).Error
	return err
}
```

**Step 2: 修改 BatchDeleteTokens**

在 `BatchDeleteTokens` 中，删除前聚合每个分组的 UsedQuota 变化量并更新。

**Step 3: 运行编译验证**

Run: `go build ./...`
Expected: 编译成功

**Step 4: Commit**

```bash
git add model/token.go
git commit -m "feat(token-group): update group UsedQuota on token deletion"
```

---

## Task 11: 最终集成验证

**Step 1: 运行完整编译**

Run: `go build ./...`
Expected: 编译成功

**Step 2: 运行前端构建**

Run: `cd web && bun run build`
Expected: 构建成功

**Step 3: 手动测试清单**

1. 启动服务，创建用户，验证 `token_groups` 表自动创建
2. 创建令牌分组，验证额度约束（总和 ≤ 用户额度）
3. 将 Token 加入分组，验证分组 UsedQuota 更新
4. 使用分组内 Token 发起 API 请求，验证：
   - 分组额度检查生效
   - 模型权限交集生效
   - 扣费正确更新分组 UsedQuota
5. 删除分组，验证 Token 自动解除关联
6. 前端 Tab 切换、CRUD 操作正常

**Step 4: Commit**

```bash
git add -A
git commit -m "feat(token-group): final integration and cleanup"
```
