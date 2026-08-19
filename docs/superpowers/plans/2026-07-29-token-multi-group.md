# 一令牌多分组 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 将令牌由「只能关联一个分组」扩展为「一个默认分组 + 多个有序可用分组」，请求按分组排列顺序依次尝试，命中即锁定该分组倍率与组内渠道路由。

**Architecture:** 独立多分组模式（不重载 auto）。令牌新增有序 `Groups` JSON 数组字段（不含默认 `Group`）。鉴权层透传，`channel_select` 新增多分组分支复用现有 auto 跨组状态机（`AutoGroupIndex` + `priorityRetry`），倍率/选渠道/计费全部复用不改。

**Tech Stack:** Go 1.22+ / Gin / GORM v2；React 18 / Semi Design（仅 web/classic）。

## Global Constraints

- JSON marshal/unmarshal 必须用 `common/json.go` 封装（`common.Marshal` / `common.Unmarshal`），禁止直接 `encoding/json`。
- 数据库须同时兼容 SQLite / MySQL >= 5.7.8 / PostgreSQL >= 9.6。新列用 `TEXT`，靠 GORM `AutoMigrate` 自动加列，不手写 DDL。
- 受保护标识（new-api / QuantumNous）严禁改动。
- Go 测试用 `github.com/stretchr/testify/require`（setup/fatal）+ `assert`（值校验），table-driven。
- 前端仅改 `web/classic`；`web/default` 本轮不动。
- 重试预算策略甲：每组独立满额 `RetryTimes`，切组 `SetRetry(0)` 归零，无跨组总上限。
- 不动文件：`setting/ratio_setting/group_ratio.go`、`relay/helper/price.go`、`service/quota.go`、`model/ability.go`、`model/log.go`、`service/log_info_generate.go`、`middleware/model-rate-limit.go`、`web/default/`。

---

### Task 1: Token 模型新增 Groups 字段与解析方法

**Files:**
- Modify: `model/token.go:29`（Token struct）、`model/token.go:312-314`（Update Select）
- Test: `model/token_test.go`（新建，参考 `model/token_dept_test.go`）

**Interfaces:**
- Produces: `Token.Groups string`（JSON 数组字符串）；`func (token *Token) GetGroupsList() []string`（解析 JSON，失败/空返回空切片）。

- [ ] **Step 1: 写失败测试**

新建 `model/token_test.go`：

```go
package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestToken_GetGroupsList(t *testing.T) {
	cases := []struct {
		name   string
		groups string
		want   []string
	}{
		{"empty", "", []string{}},
		{"emptyArray", "[]", []string{}},
		{"single", `["vip"]`, []string{"vip"}},
		{"ordered", `["gpt_tier2","cheap"]`, []string{"gpt_tier2", "cheap"}},
		{"invalid", `not-json`, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tk := &Token{Groups: tc.groups}
			assert.Equal(t, tc.want, tk.GetGroupsList())
		})
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./model/ -run TestToken_GetGroupsList -v`
Expected: 编译失败 —— `tk.GetGroupsList undefined` 且 `Groups` 字段不存在。

- [ ] **Step 3: 加字段 + 方法 + Update Select**

`model/token.go`，在 `CrossGroupRetry` 字段（:30）后新增：

```go
	Groups              string         `json:"groups" gorm:"type:text"` // 有序可用分组 JSON 数组，不含默认 Group；空=未启用多分组
```

在 `model/token.go` 顶部 import 确认含 `"github.com/QuantumNous/new-api/common"`（已有则跳过），并在 `Clean()` 方法附近新增：

```go
// GetGroupsList 解析 Groups JSON 数组；空或非法返回空切片。
func (token *Token) GetGroupsList() []string {
	result := make([]string, 0)
	if token.Groups == "" {
		return result
	}
	if err := common.Unmarshal([]byte(token.Groups), &result); err != nil {
		return make([]string, 0)
	}
	return result
}
```

修改 `model/token.go:312-314` 的 Update Select，在 `"cross_group_retry"` 后加 `"groups"`：

```go
	err = DB.Model(token).Select("name", "status", "expired_time", "remain_quota", "unlimited_quota",
		"model_limits_enabled", "model_limits", "allow_ips", "group", "cross_group_retry", "groups", "dept_id", "remark",
		"rpm_limit", "channel_route_enabled", "channel_route_id").Updates(token).Error
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./model/ -run TestToken_GetGroupsList -v`
Expected: PASS（5 个子用例全过）。

- [ ] **Step 5: 编译验证（确认 AutoMigrate 自动加列）**

Run: `go build ./...`
Expected: 编译成功。`model/main.go:284` 的 `&Token{}` 已在 AutoMigrate 列表，新列由 GORM 自动 `ADD COLUMN`，三库通用，无需手写迁移。

- [ ] **Step 6: Commit**

```bash
git add model/token.go model/token_test.go
git commit -m "feat(token-multi-group): add Groups field and GetGroupsList to Token model"
```

---

### Task 2: 新增 ContextKeyTokenGroups 常量

**Files:**
- Modify: `constant/context_key.go:21`

**Interfaces:**
- Produces: `constant.ContextKeyTokenGroups ContextKey = "token_groups"`。

- [ ] **Step 1: 加常量**

`constant/context_key.go`，在 `ContextKeyTokenCrossGroupRetry`（:21）后新增：

```go
	ContextKeyTokenGroups            ContextKey = "token_groups"
```

- [ ] **Step 2: 编译验证**

Run: `go build ./...`
Expected: 编译成功。

- [ ] **Step 3: Commit**

```bash
git add constant/context_key.go
git commit -m "feat(token-multi-group): add ContextKeyTokenGroups context key"
```

---

### Task 3: 鉴权层透传令牌多分组到 context

**Files:**
- Modify: `middleware/auth.go:516`（`SetupContextForToken`，`ContextKeyTokenGroup` 设置处附近）

**Interfaces:**
- Consumes: `constant.ContextKeyTokenGroups`（Task 2）、`Token.GetGroupsList()`（Task 1）。
- Produces: context 中 `token_groups` = `[]string`（令牌可用分组有序列表，不含默认 Group）。

- [ ] **Step 1: 透传多分组**

`middleware/auth.go`，在 `common.SetContextKey(c, constant.ContextKeyTokenGroup, token.Group)`（:516）后新增一行：

```go
	common.SetContextKey(c, constant.ContextKeyTokenGroups, token.GetGroupsList())
```

不改动现有单分组校验（:429-445）——默认分组 `Group` 仍按原逻辑校验并设 `UsingGroup`；`Groups` 的越权过滤留待 channel_select 取交集（Task 5），鉴权层不重复。

- [ ] **Step 2: 编译验证**

Run: `go build ./...`
Expected: 编译成功。

- [ ] **Step 3: Commit**

```bash
git add middleware/auth.go
git commit -m "feat(token-multi-group): pass token groups list to request context"
```

---

### Task 4: RetryParam 承载令牌多分组并在路由入口填充

**Files:**
- Modify: `service/channel_select.go:14-25`（RetryParam struct）
- Modify: `controller/relay.go:193-199`（getChannel 的 RetryParam 构造处）

**Interfaces:**
- Consumes: `constant.ContextKeyTokenGroups`（Task 2）。
- Produces: `RetryParam.TokenGroups []string` 字段，供 Task 5 的多分组分支读取。

- [ ] **Step 1: RetryParam 加字段**

`service/channel_select.go` 的 `RetryParam` struct（:14），在 `UsedChannelIds` 后新增：

```go
	// TokenGroups 是令牌绑定的有序可用分组（不含默认分组）。非空时启用多分组路由。
	// Request-scoped；独立于全局 auto 分组。
	TokenGroups []string
```

- [ ] **Step 2: 路由入口填充**

`controller/relay.go` 的 `retryParam` 构造（:193-199），在 `Retry: common.GetPointer(0),` 后新增：

```go
		TokenGroups: common.GetContextKeyStringSlice(c, constant.ContextKeyTokenGroups),
```

`common.GetContextKeyStringSlice` 已存在于 `common/gin.go:177`，直接调用即可，无需新增。

- [ ] **Step 3: 编译验证**

Run: `go build ./...`
Expected: 编译成功。

- [ ] **Step 4: Commit**

```bash
git add service/channel_select.go controller/relay.go
git commit -m "feat(token-multi-group): carry token groups in RetryParam from relay entry"
```

---

### Task 5: 候选分组队列构造（默认置顶 + 去重 + 用户可用分组交集越权过滤）

**Files:**
- Modify: `service/channel_select.go`（新增未导出辅助函数）
- Test: `service/channel_select_test.go`（新建）

**Interfaces:**
- Consumes: `RetryParam.TokenGroups`（Task 4）、`RetryParam.TokenGroup`（默认分组）、`GetUserUsableGroups(userGroup)` (`service/group.go:10`，返回 `map[string]string`)。
- Produces: `func buildTokenGroupCandidates(defaultGroup string, tokenGroups []string, userGroup string) []string`
  行为契约：返回值 = 保序去重(`[defaultGroup] + tokenGroups`) 与 `GetUserUsableGroups(userGroup)` 的交集；`defaultGroup` 若在用户可用集内则恒为首位；`defaultGroup` 为空时不加入；结果保持输入顺序。

- [ ] **Step 1: 写失败测试**

新建 `service/channel_select_test.go`。注意 `GetUserUsableGroups` 依赖 `setting.GetUserUsableGroupsCopy()`，测试用 `setting.UpdateUserUsableGroupsByJSONString` 显式初始化可用分组集：

```go
package service

import (
	"testing"

	"github.com/QuantumNous/new-api/setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildTokenGroupCandidates(t *testing.T) {
	// 显式初始化：用户可用分组 = default, vip, cheap（不含 blocked）
	err := setting.UpdateUserUsableGroupsByJSONString(
		`{"default":"默认","vip":"VIP","cheap":"廉价"}`)
	require.NoError(t, err)

	cases := []struct {
		name         string
		defaultGroup string
		tokenGroups  []string
		userGroup    string
		want         []string
	}{
		{"emptyGroups_fallbackDefault", "default", nil, "default", []string{"default"}},
		{"defaultPinnedFirst", "default", []string{"vip", "cheap"}, "default",
			[]string{"default", "vip", "cheap"}},
		{"dedupDefaultInGroups", "vip", []string{"vip", "cheap"}, "default",
			[]string{"vip", "cheap"}},
		{"overreachFilteredOut", "default", []string{"vip", "blocked"}, "default",
			[]string{"default", "vip"}},
		{"emptyDefault_onlyGroups", "", []string{"vip"}, "default", []string{"vip"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := buildTokenGroupCandidates(tc.defaultGroup, tc.tokenGroups, tc.userGroup)
			assert.Equal(t, tc.want, got)
		})
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./service/ -run TestBuildTokenGroupCandidates -v`
Expected: 编译失败 —— `buildTokenGroupCandidates undefined`。

- [ ] **Step 3: 实现候选队列构造**

`service/channel_select.go` 新增：

```go
// buildTokenGroupCandidates 构造多分组路由的候选队列：
// 保序去重([defaultGroup] + tokenGroups)，再与用户可用分组取交集。
// 默认分组若在用户可用集内恒为首位；越权分组被静默剔除。
func buildTokenGroupCandidates(defaultGroup string, tokenGroups []string, userGroup string) []string {
	usable := GetUserUsableGroups(userGroup)
	ordered := make([]string, 0, len(tokenGroups)+1)
	if defaultGroup != "" {
		ordered = append(ordered, defaultGroup)
	}
	ordered = append(ordered, tokenGroups...)

	seen := make(map[string]bool, len(ordered))
	result := make([]string, 0, len(ordered))
	for _, g := range ordered {
		if g == "" || seen[g] {
			continue
		}
		seen[g] = true
		if _, ok := usable[g]; ok {
			result = append(result, g)
		}
	}
	return result
}
```

- [ ] **Step 4: 运行确认通过**

Run: `go test ./service/ -run TestBuildTokenGroupCandidates -v`
Expected: PASS（5 个子用例全过）。

- [ ] **Step 5: Commit**

```bash
git add service/channel_select.go service/channel_select_test.go
git commit -m "feat(token-multi-group): add candidate group queue builder with overreach filtering"
```

---

### Task 6: channel_select 多分组路由分支（复用 auto 跨组状态机，策略甲）

**Files:**
- Modify: `service/channel_select.go:96-175`（`CacheGetRandomSatisfiedChannel`，在 `param.TokenGroup == "auto"` 分支前插入多分组分支）
- Test: `service/channel_select_test.go`（追加行为契约测试）

**Interfaces:**
- Consumes: `RetryParam.TokenGroups`（Task 4）、`buildTokenGroupCandidates`（Task 5）、`model.GetRandomSatisfiedChannel`、`constant.ContextKeyAutoGroup` / `ContextKeyAutoGroupIndex` / `ContextKeyTokenCrossGroupRetry`、`common.RetryTimes`。
- 行为契约（锁行为不锁实现）：
  - 令牌 `TokenGroups` 非空时进入多分组分支，候选 = `buildTokenGroupCandidates(param.TokenGroup, param.TokenGroups, userGroup)`；
  - 按候选顺序逐组尝试，命中即 `SetContextKey(ContextKeyAutoGroup, 组)` 并返回该组（供 HandleGroupRatio 回填倍率）；
  - 当前组 `GetRandomSatisfiedChannel` 返回 nil（该组无此模型可用渠道）→ 跳到下一组、组内重试计数归零；
  - **切组只在「组无此模型渠道」或「组内重试耗尽（priorityRetry >= RetryTimes）」时发生，单渠道失败不切组**；
  - 每组独立满额 `RetryTimes`（策略甲），无跨组总上限；
  - `TokenGroups` 为空时不进入本分支，走原 auto / 单分组逻辑（行为零变化）。

- [ ] **Step 1: 写失败测试（行为契约）**

`service/channel_select_test.go` 追加。此测试验证「候选队列为空时的降级」这一可纯函数验证的契约（渠道命中依赖 DB/缓存，放到集成手测清单，见 Task 9）：

```go
func TestMultiGroupCandidates_EmptyFallback(t *testing.T) {
	err := setting.UpdateUserUsableGroupsByJSONString(`{"default":"默认"}`)
	require.NoError(t, err)

	// 令牌多分组全部越权 → 候选仅剩默认分组
	got := buildTokenGroupCandidates("default", []string{"blocked1", "blocked2"}, "default")
	assert.Equal(t, []string{"default"}, got)

	// 默认为空且多分组全越权 → 候选为空（路由分支应回退，不 panic）
	got2 := buildTokenGroupCandidates("", []string{"blocked1"}, "default")
	assert.Empty(t, got2)
}
```

- [ ] **Step 2: 运行确认失败/通过基线**

Run: `go test ./service/ -run TestMultiGroupCandidates_EmptyFallback -v`
Expected: PASS（依赖 Task 5 的 `buildTokenGroupCandidates`，此步锁定空候选契约）。

- [ ] **Step 3: 插入多分组路由分支**

`service/channel_select.go`，将 `CacheGetRandomSatisfiedChannel` 的分支结构改为「多分组 → auto → 单分组」三选一。在现有 `if param.TokenGroup == "auto" {` 之前插入：

```go
	if len(param.TokenGroups) > 0 {
		candidates := buildTokenGroupCandidates(param.TokenGroup, param.TokenGroups, userGroup)
		if len(candidates) == 0 {
			return nil, selectGroup, errors.New("no usable group for token multi-group routing")
		}

		startGroupIndex := 0
		crossGroupRetry := common.GetContextKeyBool(param.Ctx, constant.ContextKeyTokenCrossGroupRetry)
		if lastGroupIndex, exists := common.GetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex); exists {
			if idx, ok := lastGroupIndex.(int); ok {
				startGroupIndex = idx
			}
		}

		for i := startGroupIndex; i < len(candidates); i++ {
			group := candidates[i]
			priorityRetry := param.GetRetry()
			if i > startGroupIndex {
				priorityRetry = 0
			}
			channel, _ = model.GetRandomSatisfiedChannel(group, param.ModelName, priorityRetry, param.RequestPath, param.UsedChannelIds)
			if channel == nil {
				// 当前分组无该模型可用渠道 → 跳到下一组，组内重试归零（策略甲）
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i+1)
				param.SetRetry(0)
				continue
			}
			common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroup, group)
			selectGroup = group
			if crossGroupRetry && priorityRetry >= common.RetryTimes {
				// 组内重试耗尽 → 本次仍用当前组，下次重试切下一组（策略甲：切组归零）
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i+1)
				param.SetRetry(0)
				param.ResetRetryNextTry()
			} else {
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i)
			}
			break
		}
	} else if param.TokenGroup == "auto" {
		// ... 现有 auto 分支保持不变 ...
```

注意：原 `if param.TokenGroup == "auto" {` 改为 `} else if param.TokenGroup == "auto" {`，原结尾 `} else {`（单分组直选）保持不变。多分组分支复用 auto 的 `AutoGroupIndex` + `priorityRetry` 状态机，与外层 `relay.go:204 retryLoop` 协作实现「组内兜底优先、跨组兜底其次」。

- [ ] **Step 4: 编译 + 全量回归**

Run: `go build ./... && go test ./service/ ./model/ -v`
Expected: 编译成功；候选队列 + 空回退测试通过；现有 service/model 测试不回归。

- [ ] **Step 5: Commit**

```bash
git add service/channel_select.go service/channel_select_test.go
git commit -m "feat(token-multi-group): add multi-group routing branch reusing auto cross-group state machine"
```

---

### Task 7: 令牌 CRUD API 支持 groups 字段 + 写入越权校验

**Files:**
- Modify: `controller/token.go`（AddToken:239-258、UpdateToken:347、UpdateTokenAdmin:645，新增越权校验辅助函数）
- Test: `controller/token_groups_test.go`（新建，测越权校验纯逻辑）

**Interfaces:**
- Consumes: `Token.GetGroupsList()`（Task 1）、`service.GetUserUsableGroups(userGroup)`。
- Produces: `func validateTokenGroups(groups []string, userGroup string) (invalid string, ok bool)`
  行为契约：groups 中每个分组都 ∈ 用户可用分组则 `ok=true`；否则返回首个越权分组名 + `ok=false`。空 groups 恒 `ok=true`。

- [ ] **Step 1: 写失败测试**

新建 `controller/token_groups_test.go`：

```go
package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateTokenGroups(t *testing.T) {
	err := setting.UpdateUserUsableGroupsByJSONString(`{"default":"默认","vip":"VIP"}`)
	require.NoError(t, err)

	cases := []struct {
		name       string
		groups     []string
		userGroup  string
		wantOk     bool
		wantBadHas bool
	}{
		{"empty", nil, "default", true, false},
		{"allValid", []string{"vip"}, "default", true, false},
		{"hasOverreach", []string{"vip", "blocked"}, "default", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bad, ok := validateTokenGroups(tc.groups, tc.userGroup)
			assert.Equal(t, tc.wantOk, ok)
			assert.Equal(t, tc.wantBadHas, bad != "")
		})
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./controller/ -run TestValidateTokenGroups -v`
Expected: 编译失败 —— `validateTokenGroups undefined`。

- [ ] **Step 3: 实现校验函数 + 三处写入接线**

`controller/token.go` 新增（放在 `validateTokenQuotaAgainstDept` 附近）：

```go
// validateTokenGroups 校验令牌可用分组是否都在用户可用分组内。
// 返回首个越权分组名与是否全部合法；空分组恒合法。
func validateTokenGroups(groups []string, userGroup string) (string, bool) {
	if len(groups) == 0 {
		return "", true
	}
	usable := service.GetUserUsableGroups(userGroup)
	for _, g := range groups {
		if g == "" {
			continue
		}
		if _, ok := usable[g]; !ok {
			return g, false
		}
	}
	return "", true
}
```

在 `AddToken`（:236 `applyAdminTokenPolicy` 之后、:239 cleanToken 构造之前）加校验（用户分组用 `model.GetUserGroup(id, false)`，签名 `(string, error)`）：

```go
	userGroup, err := model.GetUserGroup(c.GetInt("id"), false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if bad, ok := validateTokenGroups(token.GetGroupsList(), userGroup); !ok {
		common.ApiError(c, fmt.Errorf("无权将令牌分配到分组 %s", bad))
		return
	}
```

并在 `AddToken` 的 cleanToken 构造（:257 `ChannelRouteId` 后）加：

```go
		Groups:              token.Groups,
```

在 `UpdateToken`（:348 `cleanToken.CrossGroupRetry` 后）与 `UpdateTokenAdmin`（:646 同位置）各加：

```go
		cleanToken.Groups = token.Groups
```

并在这两个函数的赋值块前，各加 `validateTokenGroups` 校验。userGroup 取被改令牌所属用户：用 `model.GetUserGroup(cleanToken.UserId, false)`（`cleanToken` 是从 DB 载入的原令牌，`UserId` 已填充）：

```go
	userGroup, err := model.GetUserGroup(cleanToken.UserId, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if bad, ok := validateTokenGroups(token.GetGroupsList(), userGroup); !ok {
		common.ApiError(c, fmt.Errorf("无权将令牌分配到分组 %s", bad))
		return
	}
```

注意 `err` 变量若在函数内已声明则用 `=` 而非 `:=`，避免 shadow。

- [ ] **Step 4: 运行测试 + 编译**

Run: `go test ./controller/ -run TestValidateTokenGroups -v && go build ./...`
Expected: PASS + 编译成功。

- [ ] **Step 5: Commit**

```bash
git add controller/token.go controller/token_groups_test.go
git commit -m "feat(token-multi-group): support groups field in token CRUD with overreach validation"
```

---

### Task 8: 前端令牌编辑弹窗新增「可用分组」（仅 web/classic）

**Files:**
- Modify: `web/classic/src/components/table/tokens/modals/EditTokenModal.jsx`
- Modify: `web/classic/src/i18n/locales/zh.json`、`web/classic/src/i18n/locales/en.json`

**Interfaces:**
- Consumes: 后端 `groups` 字段（Task 7，JSON 数组字符串）；已有 `groups` state（可选分组选项，:71）。
- 行为契约：新增多选字段 `token_groups`，选项来源 = 已加载的用户可用分组（复用 `groups` state，:256）；提交时序列化为 JSON 数组字符串存入 `groups`；回显时把后端 `groups` 字符串解析为数组。

- [ ] **Step 1: 初值加字段**

`EditTokenModal.jsx` 的 `getInitValues`（:91 附近，`group: ''` 后）加：

```jsx
    token_groups: [],
```

- [ ] **Step 2: 回显解析（loadToken 内，model_limits split 块 :318-324 之后）**

```jsx
    if (data.groups !== '' && data.groups != null) {
      try {
        data.token_groups =
          typeof data.groups === 'string' ? JSON.parse(data.groups) : data.groups;
      } catch (e) {
        data.token_groups = [];
      }
    } else {
      data.token_groups = [];
    }
```

- [ ] **Step 3: 提交序列化（submit 内，model_limits join 块 :410 之后，两处 submit 分支都要加）**

```jsx
      localInputs.groups = JSON.stringify(
        Array.isArray(localInputs.token_groups) ? localInputs.token_groups : [],
      );
      delete localInputs.token_groups;
```

- [ ] **Step 4: 加多选 UI（令牌分组 Select 之后，:622 `</Col>` 后插入新 Col）**

```jsx
                  <Col span={24}>
                    <Form.Select
                      field='token_groups'
                      label={t('可用分组')}
                      placeholder={t('按顺序作为调用优先级，从上到下依次尝试')}
                      multiple
                      optionList={groups}
                      renderOptionItem={renderGroupOption}
                      showClear
                      style={{ width: '100%' }}
                      extraText={t('绑定过多分组会放大失败重试的延迟')}
                    />
                  </Col>
```

说明：Semi `Form.Select multiple` 保留用户选择顺序即优先级顺序（数组序）；本轮先用多选实现，拖拽排序可作为后续增强（不阻塞核心功能）。

- [ ] **Step 5: i18n key**

`web/classic/src/i18n/locales/zh.json` 与 `en.json` 各加（若构建报缺 key）：

```
zh.json:  "可用分组": "可用分组", "按顺序作为调用优先级，从上到下依次尝试": "按顺序作为调用优先级，从上到下依次尝试", "绑定过多分组会放大失败重试的延迟": "绑定过多分组会放大失败重试的延迟"
en.json:  "可用分组": "Available Groups", "按顺序作为调用优先级，从上到下依次尝试": "Order = call priority, tried top-down", "绑定过多分组会放大失败重试的延迟": "Binding too many groups amplifies retry latency"
```

- [ ] **Step 6: 前端构建验证**

Run: `cd web/classic && bun run build`
Expected: 构建成功。

- [ ] **Step 7: Commit**

```bash
git add web/classic/src/components/table/tokens/modals/EditTokenModal.jsx web/classic/src/i18n/locales/zh.json web/classic/src/i18n/locales/en.json
git commit -m "feat(token-multi-group): add available groups multi-select to classic token editor"
```

---

### Task 9: 集成手测与最终验证

纯函数逻辑已由 Task 1/5/6/7 的单测覆盖；渠道命中依赖真实 DB + 内存缓存 + 多渠道数据，用手测清单验证端到端。

**前置：** 本机 Docker 内 PG（见项目 dev-specs），或 SQLite 快速起。准备 2 个分组（如 `gpt_tier1`、`gpt_tier2`），各挂 1+ 渠道，两组都提供同一模型（如 `gpt-5`），其中 `gpt_tier1` 的渠道设为不可用以触发跨组。

- [ ] **Step 1: 全量编译 + 后端测试**

Run: `go build ./... && go test ./model/ ./service/ ./controller/ -v`
Expected: 全绿。

- [ ] **Step 2: 前端构建**

Run: `cd web/classic && bun run build`
Expected: 成功。

- [ ] **Step 3: 手测清单**

1. 建令牌，默认分组 `gpt_tier1`，可用分组勾选 `[gpt_tier2]`；DB 查 `tokens.groups` = `["gpt_tier2"]`。
2. 用该令牌调 `gpt-5`：`gpt_tier1` 渠道不可用 → 跨组落到 `gpt_tier2` 成功；查日志 `Log.Group=gpt_tier2`、`other.group_ratio` = gpt_tier2 倍率（验证按命中分组计费）。
3. 两组都可用时：命中默认分组 `gpt_tier1`（置顶最高优先级），倍率为 gpt_tier1。
4. 越权：编辑令牌可用分组填一个用户无权分组 → API 返回「无权将令牌分配到分组 X」。
5. 兼容：旧令牌（`groups` 空）调用行为与改动前一致，单分组直选。
6. 重试预算（策略甲）：`gpt_tier1` 组内多渠道时，单渠道失败在组内重试（不立即切组）；组内耗尽才切 `gpt_tier2`。

- [ ] **Step 4: 清理临时数据 + 最终 Commit**

```bash
git add -A
git commit -m "test(token-multi-group): integration verification checklist"
```

---

## Self-Review 结果

**1. Spec 覆盖：**
- 数据模型（spec §2）→ Task 1 ✓
- 候选队列构造（§3）→ Task 5 ✓
- channel_select 跨组改造 + 重试预算策略甲（§4）→ Task 6 ✓
- 计费不改（§5）→ 无代码任务，Task 9 手测验证倍率归属 ✓
- 鉴权透传（§6）→ Task 3 + Task 4 ✓
- 令牌 CRUD API + 三层越权分工（§7）→ Task 7（controller 写入拦截）+ Task 5（channel_select 路由交集）+ Task 3（auth 不重复）✓
- 前端 classic（§8）→ Task 8 ✓
- 迁移兼容/限流不改（§9）→ Task 1 Step 5（AutoMigrate 自动加列）+ Global Constraints（限流不动）✓
- 测试计划（§10）→ Task 1/5/6/7 单测 + Task 9 手测 ✓
- 改动文件清单（§11）→ 全部落到 Task ✓

**2. 占位符扫描：** 无 TBD/TODO；每个代码步骤含完整代码；命令含预期输出。

**3. 类型一致性：**
- `GetGroupsList() []string`（Task 1）在 Task 3/7 调用一致。
- `buildTokenGroupCandidates(defaultGroup, tokenGroups, userGroup string) []string`（Task 5）在 Task 6 调用一致。
- `validateTokenGroups(groups []string, userGroup string) (string, bool)`（Task 7）三处写入调用一致。
- `RetryParam.TokenGroups []string`（Task 4）在 Task 6 读取一致。
- `model.GetUserGroup(id, false) (string, error)`（已核实）在 Task 7 调用一致。
- context key `ContextKeyTokenGroups`（Task 2）在 Task 3 写、Task 4 读一致。

**4. 实现层检查（锁行为不锁实现）：** Task 6 的路由分支代码块显式标注为「行为契约」，切组条件、策略甲归零、单渠道失败不切组均以行为描述锁定；倍率/选渠道复用现有实现未写死新逻辑。

无未决问题，计划完成。







