# 修复部门额度限制失效 - 实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 修复部门（TokenDept）额度限制失效的 bug，确保部门 used_quota 在所有消费路径中正确更新，且部门额度检查不被 trust bypass 绕过。

**Architecture:** 提取公共函数 `postUpdateTokenDeptQuota` 处理部门额度更新，在三条消费路径（Text/Audio/Wss）中调用；在 `BillingSession.preConsume` 中添加独立于 trust bypass 的部门额度硬检查。

**Tech Stack:** Go, Gin, GORM, Redis, SQLite (测试), testify

---

### Task 1: 提取公共函数 `postUpdateTokenDeptQuota`

**Files:**
- Modify: `service/quota.go`
- Test: `service/quota_dept_test.go`

**Step 1: 写失败测试**

在 `service/quota_dept_test.go` 末尾添加：

```go
// --- postUpdateTokenDeptQuota ---

func TestPostUpdateTokenDeptQuota_UpdatesUsedQuota(t *testing.T) {
	truncateDeptQuotaTables(t)
	dept := seedDeptForService(t, 1, "dept-post-update", 10000, 3000)
	ri := makeRelayInfo(0, "", false, dept.Id)

	postUpdateTokenDeptQuota(ri, 500)

	updated, err := model.GetTokenDeptById(dept.Id)
	require.NoError(t, err)
	assert.Equal(t, 3500, updated.UsedQuota)
}

func TestPostUpdateTokenDeptQuota_NoDept(t *testing.T) {
	// TokenDeptId == 0 时不应 panic 或报错
	ri := makeRelayInfo(0, "", false, 0)
	postUpdateTokenDeptQuota(ri, 500) // should be no-op
}

func TestPostUpdateTokenDeptQuota_ZeroQuota(t *testing.T) {
	truncateDeptQuotaTables(t)
	dept := seedDeptForService(t, 1, "dept-zero", 10000, 3000)
	ri := makeRelayInfo(0, "", false, dept.Id)

	postUpdateTokenDeptQuota(ri, 0)

	updated, err := model.GetTokenDeptById(dept.Id)
	require.NoError(t, err)
	assert.Equal(t, 3000, updated.UsedQuota)
}
```

**Step 2: 运行测试确认失败**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./service/ -run "TestPostUpdateTokenDeptQuota" -v`
Expected: FAIL — `postUpdateTokenDeptQuota` 未定义

**Step 3: 实现 `postUpdateTokenDeptQuota`**

在 `service/quota.go` 中，`PostConsumeQuota` 函数之后添加：

```go
// postUpdateTokenDeptQuota 更新令牌部门已用额度（DB + Redis 缓存）。
// 从 PostConsumeQuota 中提取的公共逻辑，供所有消费路径复用。
func postUpdateTokenDeptQuota(relayInfo *relaycommon.RelayInfo, quota int) {
	if relayInfo == nil || relayInfo.TokenDeptId <= 0 || quota == 0 {
		return
	}
	if common.BatchUpdateEnabled {
		model.AddTokenDeptBatchUpdate(relayInfo.TokenDeptId, quota)
	} else {
		if updateErr := model.UpdateTokenDeptUsedQuota(relayInfo.TokenDeptId, quota); updateErr != nil {
			common.SysLog(fmt.Sprintf("failed to update token dept used quota: %s", updateErr.Error()))
		}
	}
	if common.RedisEnabled {
		_ = model.CacheIncrTokenDeptUsedQuota(relayInfo.TokenDeptId, int64(quota))
	}
	// 超限告警
	if dept, err := model.GetTokenDeptCache(relayInfo.TokenDeptId); err == nil {
		if dept.QuotaLimit > 0 && dept.UsedQuota > dept.QuotaLimit {
			common.SysLog(fmt.Sprintf("WARNING: token dept %d used_quota exceeded limit after post-consume (limit=%d, used=%d)",
				relayInfo.TokenDeptId, dept.QuotaLimit, dept.UsedQuota))
		}
	}
}
```

**Step 4: 将 `PostConsumeQuota` 中的部门更新逻辑替换为调用 `postUpdateTokenDeptQuota`**

在 `service/quota.go` 的 `PostConsumeQuota` 函数中，将 lines 420-439 的部门更新块替换为：

```go
	// 更新令牌部门已用额度
	postUpdateTokenDeptQuota(relayInfo, quota)
```

**Step 5: 运行测试确认通过**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./service/ -run "TestPostUpdateTokenDeptQuota|TestPreConsumeTokenQuota" -v`
Expected: ALL PASS

**Step 6: Commit**

```bash
git add service/quota.go service/quota_dept_test.go
git commit -m "refactor: extract postUpdateTokenDeptQuota from PostConsumeQuota"
```

---

### Task 2: 在 PostTextConsumeQuota 中补充部门额度更新

**Files:**
- Modify: `service/text_quota.go:330` — SettleBilling 调用之后

**Step 1: 在 `service/text_quota.go` 的 `PostTextConsumeQuota` 中，line 332（`SettleBilling` 调用之后）插入：**

```go
	// 更新令牌部门已用额度
	if summary.TotalTokens != 0 {
		postUpdateTokenDeptQuota(relayInfo, summary.Quota)
	}
```

注意：仅在 `TotalTokens != 0` 时更新，与 line 322 的条件一致（TotalTokens == 0 时 quota 会被设为 0 或不扣费）。

**Step 2: 编译检查**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./service/`
Expected: 编译通过

**Step 3: 运行已有测试确认无回归**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./service/ -v -count=1`
Expected: ALL PASS

**Step 4: Commit**

```bash
git add service/text_quota.go
git commit -m "fix: add dept quota update to PostTextConsumeQuota"
```

---

### Task 3: 在 PostAudioConsumeQuota 中补充部门额度更新

**Files:**
- Modify: `service/quota.go:319` — SettleBilling 调用之后

**Step 1: 在 `service/quota.go` 的 `PostAudioConsumeQuota` 中，line 319（`SettleBilling` 调用之后）插入：**

```go
	// 更新令牌部门已用额度
	if totalTokens != 0 {
		postUpdateTokenDeptQuota(relayInfo, quota)
	}
```

**Step 2: 编译检查**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./service/`
Expected: 编译通过

**Step 3: Commit**

```bash
git add service/quota.go
git commit -m "fix: add dept quota update to PostAudioConsumeQuota"
```

---

### Task 4: 在 PostWssConsumeQuota 中补充部门额度更新

**Files:**
- Modify: `service/quota.go:214` — `UpdateChannelUsedQuota` 之后

**Step 1: 在 `service/quota.go` 的 `PostWssConsumeQuota` 中，line 214（`model.UpdateChannelUsedQuota` 之后，`logModel` 赋值之前）插入：**

```go
	// 更新令牌部门已用额度
	if totalTokens != 0 {
		postUpdateTokenDeptQuota(relayInfo, quota)
	}
```

**Step 2: 编译检查**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./service/`
Expected: 编译通过

**Step 3: Commit**

```bash
git add service/quota.go
git commit -m "fix: add dept quota update to PostWssConsumeQuota"
```

---

### Task 5: 在 preConsume 中添加部门额度硬检查

**Files:**
- Modify: `service/billing_session.go:149-150` — preConsume 方法开头
- Test: `service/quota_dept_test.go`

**Step 1: 写失败测试**

在 `service/quota_dept_test.go` 末尾添加：

```go
// --- checkTokenDeptQuota ---

func TestCheckTokenDeptQuota_WithinLimit(t *testing.T) {
	truncateDeptQuotaTables(t)
	dept := seedDeptForService(t, 1, "dept-check-ok", 10000, 3000)
	err := checkTokenDeptQuota(dept.Id, 2000)
	assert.NoError(t, err)
}

func TestCheckTokenDeptQuota_ExceedLimit(t *testing.T) {
	truncateDeptQuotaTables(t)
	dept := seedDeptForService(t, 1, "dept-check-exceed", 10000, 8000)
	err := checkTokenDeptQuota(dept.Id, 3000)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "token dept quota is not enough")
}

func TestCheckTokenDeptQuota_ExactLimit(t *testing.T) {
	truncateDeptQuotaTables(t)
	dept := seedDeptForService(t, 1, "dept-check-exact", 10000, 8000)
	err := checkTokenDeptQuota(dept.Id, 2000)
	assert.NoError(t, err)
}

func TestCheckTokenDeptQuota_NoLimit(t *testing.T) {
	truncateDeptQuotaTables(t)
	dept := seedDeptForService(t, 1, "dept-check-nolimit", 0, 99999)
	err := checkTokenDeptQuota(dept.Id, 50000)
	assert.NoError(t, err)
}

func TestCheckTokenDeptQuota_NoDept(t *testing.T) {
	err := checkTokenDeptQuota(0, 1000)
	assert.NoError(t, err)
}
```

**Step 2: 运行测试确认失败**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./service/ -run "TestCheckTokenDeptQuota" -v`
Expected: FAIL — `checkTokenDeptQuota` 未定义

**Step 3: 实现 `checkTokenDeptQuota` 并在 `preConsume` 中调用**

在 `service/billing_session.go` 中，`preConsume` 方法之前添加：

```go
// checkTokenDeptQuota 检查部门额度是否足够。
// 独立于 trust bypass，确保部门额度始终被校验。
func checkTokenDeptQuota(deptId int, quota int) error {
	if deptId <= 0 {
		return nil
	}
	dept, err := model.GetTokenDeptCache(deptId)
	if err != nil {
		return fmt.Errorf("获取部门信息失败: %w", err)
	}
	if dept.QuotaLimit > 0 && dept.UsedQuota+quota > dept.QuotaLimit {
		return fmt.Errorf("token dept quota is not enough, dept remain: %d, need: %d",
			dept.QuotaLimit-dept.UsedQuota, quota)
	}
	return nil
}
```

在 `preConsume` 方法中，`effectiveQuota := quota` 之后、trust 判断之前插入：

```go
	// ---- 部门额度硬限制（不受信任旁路影响）----
	if err := checkTokenDeptQuota(s.relayInfo.TokenDeptId, quota); err != nil {
		return types.NewErrorWithStatusCode(err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
```

**Step 4: 运行测试确认通过**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./service/ -run "TestCheckTokenDeptQuota|TestPreConsumeTokenQuota" -v`
Expected: ALL PASS

**Step 5: Commit**

```bash
git add service/billing_session.go service/quota_dept_test.go
git commit -m "fix: add dept quota hard check in preConsume, bypass-proof"
```

---

### Task 6: 统一 middleware 层额度检查条件

**Files:**
- Modify: `middleware/auth.go:404`

**Step 1: 将 line 404 的 `>=` 改为 `>`**

Before:
```go
if tokenDept.QuotaLimit > 0 && tokenDept.UsedQuota >= tokenDept.QuotaLimit {
```

After:
```go
if tokenDept.QuotaLimit > 0 && tokenDept.UsedQuota > tokenDept.QuotaLimit {
```

语义说明：`>=` 意味着刚好用完就拒绝，但 `preConsume` 和 `PreConsumeTokenQuota` 中用的是 `+quota >` 语义（允许刚好用完）。统一为 `>` 让 middleware 层只在已经超限时拒绝，与其他检查点一致。

**Step 2: 编译检查**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 编译通过

**Step 3: Commit**

```bash
git add middleware/auth.go
git commit -m "fix: unify dept quota check condition in middleware (>= to >)"
```

---

### Task 7: 全量测试 + 最终验证

**Step 1: 运行所有 service 测试**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./service/ -v -count=1`
Expected: ALL PASS

**Step 2: 运行所有 model 测试**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./model/ -v -count=1`
Expected: ALL PASS

**Step 3: 全量编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 编译通过

**Step 4: 最终 Commit（如有遗漏）**

```bash
git add -A
git status
# 确认无遗漏文件后
git commit -m "fix: enforce token dept quota limits across all billing paths"
```

---

## 修改文件清单

| 文件 | Task | 改动说明 |
|------|------|---------|
| `service/quota.go` | 1,3,4 | 提取 `postUpdateTokenDeptQuota`；替换 PostConsumeQuota 中旧逻辑；PostAudioConsumeQuota、PostWssConsumeQuota 中调用 |
| `service/text_quota.go` | 2 | PostTextConsumeQuota 中调用 `postUpdateTokenDeptQuota` |
| `service/billing_session.go` | 5 | 添加 `checkTokenDeptQuota` 函数；preConsume 中调用 |
| `service/quota_dept_test.go` | 1,5 | 新增 `postUpdateTokenDeptQuota` 和 `checkTokenDeptQuota` 的单元测试 |
| `middleware/auth.go` | 6 | 统一额度检查条件 `>=` → `>` |

## 未包含在本计划中（可后续跟进）

- **RedisHIncrBy 过期 key 处理**：影响范围较广（UserQuota、TokenQuota 也在用），建议单独评估后再改
- **定时重算部门 used_quota**：当前仅启动时重算，可考虑添加定时任务作为兜底
