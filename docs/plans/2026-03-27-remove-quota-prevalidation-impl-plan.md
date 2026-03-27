# 移除部门/令牌额度预校验 + 诊断增强 实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 移除创建/更新部门和令牌时的额度预校验，将额度健康检测迁移到诊断报告中。

**Architecture:** 删除 controller 层的预校验函数调用，在已有的 DiagnoseTokenDept/DiagnoseAllTokenDepts 中新增额度检测项，前端 DiagnoseModal/DiagnoseAllModal 增加对应展示。

**Tech Stack:** Go (Gin, GORM), React (Semi Design), i18next

---

## Task 1: 移除 token_dept.go 中的部门额度预校验

**Files:**
- Modify: `controller/token_dept.go:63-68` (CreateTokenDept)
- Modify: `controller/token_dept.go:117-122` (UpdateTokenDept)
- Delete function: `controller/token_dept.go:251-264` (checkTokenDeptQuota)

**Step 1: 移除 CreateTokenDept 中的 checkTokenDeptQuota 调用**

在 `controller/token_dept.go` 的 `CreateTokenDept` 函数中，删除第 63-68 行：

```go
// 删除以下代码块
	if dept.QuotaLimit > 0 {
		if err := checkTokenDeptQuota(userId, 0, dept.QuotaLimit); err != nil {
			common.ApiErrorI18n(c, i18n.MsgTokenDeptQuotaExceedUser)
			return
		}
	}
```

**Step 2: 移除 UpdateTokenDept 中的 checkTokenDeptQuota 调用**

在 `controller/token_dept.go` 的 `UpdateTokenDept` 函数中，删除第 117-122 行：

```go
// 删除以下代码块
	if dept.QuotaLimit > 0 {
		if err := checkTokenDeptQuota(userId, dept.Id, dept.QuotaLimit); err != nil {
			common.ApiErrorI18n(c, i18n.MsgTokenDeptQuotaExceedUser)
			return
		}
	}
```

**Step 3: 删除 checkTokenDeptQuota 函数**

删除 `controller/token_dept.go` 第 251-264 行的整个函数：

```go
// 删除整个函数
func checkTokenDeptQuota(userId int, excludeId int, newQuota int) error {
	existingSum, err := model.GetUserTokenDeptsQuotaSum(userId, excludeId)
	if err != nil {
		return err
	}
	userQuota, err := model.GetUserQuota(userId, false)
	if err != nil {
		return err
	}
	if existingSum+newQuota > userQuota {
		return fmt.Errorf("quota exceeded")
	}
	return nil
}
```

**Step 4: 检查 import 是否需要清理**

移除后检查 `"fmt"` 是否仍被其他代码使用（`joinModels` 和 diagnose 函数中仍使用 `fmt`），如果仍在使用则保留。

**Step 5: 编译验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 编译通过

**Step 6: Commit**

```bash
git add controller/token_dept.go
git commit -m "refactor(token-dept): remove quota pre-validation from CreateTokenDept/UpdateTokenDept"
```

---

## Task 2: 移除 token.go 中的令牌额度预校验

**Files:**
- Modify: `controller/token.go:209-215` (AddToken)
- Modify: `controller/token.go:333-339` (UpdateToken)
- Delete function: `controller/token.go:375-392` (checkTokenQuotaInDept)

**Step 1: 移除 AddToken 中的 checkTokenQuotaInDept 调用**

在 `controller/token.go` 的 `AddToken` 函数中，删除第 209-215 行：

```go
// 删除以下代码块
	// 部门额度校验：令牌额度不能超过部门剩余可分配额度
	if token.DeptId > 0 && !token.UnlimitedQuota && token.RemainQuota > 0 {
		if err := checkTokenQuotaInDept(token.DeptId, 0, token.RemainQuota); err != nil {
			common.ApiErrorI18n(c, i18n.MsgTokenDeptQuotaInsufficient)
			return
		}
	}
```

**Step 2: 移除 UpdateToken 中的 checkTokenQuotaInDept 调用**

在 `controller/token.go` 的 `UpdateToken` 函数中，删除第 333-339 行：

```go
// 删除以下代码块
	// 部门额度校验：令牌额度不能超过部门剩余可分配额度
	if cleanToken.DeptId > 0 && !cleanToken.UnlimitedQuota && cleanToken.RemainQuota > 0 {
		if err := checkTokenQuotaInDept(cleanToken.DeptId, cleanToken.Id, cleanToken.RemainQuota); err != nil {
			common.ApiErrorI18n(c, i18n.MsgTokenDeptQuotaInsufficient)
			return
		}
	}
```

**Step 3: 删除 checkTokenQuotaInDept 函数**

删除 `controller/token.go` 第 375-392 行的整个函数：

```go
// 删除整个函数
// checkTokenQuotaInDept checks if adding newRemainQuota to a dept would exceed the dept's QuotaLimit.
func checkTokenQuotaInDept(deptId int, excludeTokenId int, newRemainQuota int) error {
	dept, err := model.GetTokenDeptById(deptId)
	if err != nil {
		return err
	}
	if dept.QuotaLimit <= 0 {
		return nil // 部门无限额，不限制
	}
	existingSum, err := model.GetTokensRemainQuotaSumByDeptId(deptId, excludeTokenId)
	if err != nil {
		return err
	}
	if existingSum+newRemainQuota > dept.QuotaLimit {
		return fmt.Errorf("exceed dept quota limit")
	}
	return nil
}
```

**Step 4: 编译验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 编译通过

**Step 5: Commit**

```bash
git add controller/token.go
git commit -m "refactor(token): remove dept quota pre-validation from AddToken/UpdateToken"
```

---

## Task 3: 更新测试 — 移除预校验测试，新增无预校验行为测试

**Files:**
- Modify: `controller/token_dept_quota_test.go`

**Step 1: 重写测试文件**

删除所有 `checkTokenQuotaInDept` 的单元测试（`TestCheckTokenQuotaInDept_*` 共 5 个），以及 `TestAddToken_DeptQuotaExceed` 和 `TestUpdateToken_DeptQuotaExceed`（这两个测试期望预校验失败，现在应该成功）。

保留 `setupDeptQuotaTestDB`、`seedTestDept`、`seedTestTokenInDept` 辅助函数（诊断测试会用到）。

修改 `TestAddToken_DeptQuotaWithinLimit` 和 `TestUpdateToken_DeptQuotaWithinLimit` 保留为正常行为测试。

新增两个测试验证移除预校验后的行为：

```go
// TestAddToken_NoDeptQuotaPreValidation verifies that adding a token exceeding dept quota
// is now allowed (pre-validation removed, runtime enforcement handles it).
func TestAddToken_NoDeptQuotaPreValidation(t *testing.T) {
	setupDeptQuotaTestDB(t)
	dept := seedTestDept(t, 1, "no-precheck", 10000)
	seedTestTokenInDept(t, 1, dept.Id, "existing", 8000)

	body := map[string]interface{}{
		"name":         "exceed-token",
		"remain_quota": 5000,
		"expired_time": -1,
		"dept_id":      dept.Id,
		"group":        "default",
	}
	ctx, recorder := newAuthenticatedContext(t, http.MethodPost, "/api/token/", body, 1)
	AddToken(ctx)

	resp := decodeAPIResponse(t, recorder)
	if !resp.Success {
		t.Fatalf("expected AddToken to succeed without pre-validation, got: %s", resp.Message)
	}
}

// TestUpdateToken_NoDeptQuotaPreValidation verifies that updating a token to exceed dept quota
// is now allowed (pre-validation removed).
func TestUpdateToken_NoDeptQuotaPreValidation(t *testing.T) {
	setupDeptQuotaTestDB(t)
	dept := seedTestDept(t, 1, "no-precheck-update", 10000)
	token := seedTestTokenInDept(t, 1, dept.Id, "to-update", 3000)
	seedTestTokenInDept(t, 1, dept.Id, "other", 6000)

	body := map[string]interface{}{
		"id":           token.Id,
		"name":         "to-update",
		"remain_quota": 5000,
		"expired_time": -1,
		"dept_id":      dept.Id,
		"group":        "default",
	}
	ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/token/", body, 1)
	UpdateToken(ctx)

	resp := decodeAPIResponse(t, recorder)
	if !resp.Success {
		t.Fatalf("expected UpdateToken to succeed without pre-validation, got: %s", resp.Message)
	}
}
```

**Step 2: 运行测试**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./controller/ -run "DeptQuota|NoDeptQuota" -v`
Expected: 所有测试通过

**Step 3: Commit**

```bash
git add controller/token_dept_quota_test.go
git commit -m "test(token-dept): update tests for removed quota pre-validation"
```

---

## Task 4: 后端诊断增强 — DiagnoseTokenDept 新增额度检测

**Files:**
- Modify: `controller/token_dept.go` (DiagnoseTokenDept 函数和 diagnoseResponse 结构体)

**Step 1: 在 diagnoseResponse 结构体中新增 DeptWarnings 字段**

在 `controller/token_dept.go` 的 `diagnoseResponse` 结构体中添加：

```go
type diagnoseResponse struct {
	DeptName             string                `json:"dept_name"`
	DeptModels           []string              `json:"dept_models"`
	DeptModelLimitEnabled bool                 `json:"dept_model_limit_enabled"`
	DeptWarnings         []diagnoseWarning     `json:"dept_warnings"`
	TokenResults         []diagnoseTokenResult `json:"token_results"`
	HasIssues            bool                  `json:"has_issues"`
}
```

**Step 2: 在 DiagnoseTokenDept 函数中添加额度检测逻辑**

在 `DiagnoseTokenDept` 函数中，获取 dept 和 tokens 之后、构建 resp 之前，添加额度检测：

```go
	// --- Quota diagnostics ---
	var deptWarnings []diagnoseWarning

	// Check 1: dept quota exceeds user quota
	if dept.QuotaLimit > 0 {
		allDeptsQuotaSum, err := model.GetUserTokenDeptsQuotaSum(userId, 0)
		if err == nil {
			userQuota, err2 := model.GetUserQuota(userId, false)
			if err2 == nil && allDeptsQuotaSum > userQuota {
				deptWarnings = append(deptWarnings, diagnoseWarning{
					Type: "dept_quota_exceeds_user",
				})
			}
		}
	}

	// Check 2: token quota sum exceeds dept limit
	if dept.QuotaLimit > 0 {
		tokenQuotaSum, err := model.GetTokensRemainQuotaSumByDeptId(id, 0)
		if err == nil && tokenQuotaSum > dept.QuotaLimit {
			deptWarnings = append(deptWarnings, diagnoseWarning{
				Type: "token_quota_sum_exceeds_dept",
			})
		}
	}
```

在构建 `resp` 时赋值 `DeptWarnings`：

```go
	resp := diagnoseResponse{
		DeptName:              dept.Name,
		DeptModels:            deptModels,
		DeptModelLimitEnabled: dept.ModelLimitsEnabled,
		DeptWarnings:          deptWarnings,
		TokenResults:          make([]diagnoseTokenResult, 0, len(tokens)),
	}
```

同时，如果 `deptWarnings` 不为空，也要设置 `resp.HasIssues = true`。在函数末尾返回前添加：

```go
	if len(resp.DeptWarnings) > 0 {
		resp.HasIssues = true
	}
```

注意：对于 `!dept.ModelLimitsEnabled` 的提前返回分支，也需要在返回前执行额度检测并填充 `DeptWarnings`。

**Step 3: 编译验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 编译通过

**Step 4: Commit**

```bash
git add controller/token_dept.go
git commit -m "feat(token-dept): add quota diagnostics to DiagnoseTokenDept"
```

---

## Task 5: 后端诊断增强 — DiagnoseAllTokenDepts 新增额度检测

**Files:**
- Modify: `controller/token_dept.go` (DiagnoseAllTokenDepts 函数和 deptSummary 结构体)

**Step 1: 在 deptSummary 结构体中新增 DeptIssues 字段**

```go
	type deptSummary struct {
		DeptId      int          `json:"dept_id"`
		DeptName    string       `json:"dept_name"`
		DeptModels  []string     `json:"dept_models"`
		DeptIssues  []string     `json:"dept_issues,omitempty"`
		HasIssues   bool         `json:"has_issues"`
		IssueCount  int          `json:"issue_count"`
		TokenIssues []tokenIssue `json:"token_issues,omitempty"`
	}
```

**Step 2: 在 DiagnoseAllTokenDepts 循环中添加额度检测**

在每个 dept 的循环开头（`!dept.ModelLimitsEnabled` 判断之前），添加：

```go
		// Quota diagnostics
		if dept.QuotaLimit > 0 {
			allDeptsQuotaSum, err := model.GetUserTokenDeptsQuotaSum(userId, 0)
			if err == nil {
				userQuota, err2 := model.GetUserQuota(userId, false)
				if err2 == nil && allDeptsQuotaSum > userQuota {
					summary.DeptIssues = append(summary.DeptIssues, "dept_quota_exceeds_user")
				}
			}
			tokenQuotaSum, err := model.GetTokensRemainQuotaSumByDeptId(dept.Id, 0)
			if err == nil && tokenQuotaSum > dept.QuotaLimit {
				summary.DeptIssues = append(summary.DeptIssues, "token_quota_sum_exceeds_dept")
			}
		}
```

在 `summary.HasIssues` 判断处也考虑 `DeptIssues`：

```go
		summary.HasIssues = summary.IssueCount > 0 || len(summary.DeptIssues) > 0
```

注意：对于 `!dept.ModelLimitsEnabled` 的提前 continue 分支，需要改为先做额度检测再判断是否 continue。如果有 dept issues 则不能直接 continue，需要加入 results。

**Step 3: 编译验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 编译通过

**Step 4: Commit**

```bash
git add controller/token_dept.go
git commit -m "feat(token-dept): add quota diagnostics to DiagnoseAllTokenDepts"
```

---

## Task 6: 清理不再使用的 i18n key

**Files:**
- Modify: `i18n/keys.go:53,56` — 删除 `MsgTokenDeptQuotaInsufficient` 和 `MsgTokenDeptQuotaExceedUser`
- Modify: `i18n/locales/zh-CN.yaml:46,49` — 删除对应条目
- Modify: `i18n/locales/en.yaml:45,48` — 删除对应条目
- Modify: `i18n/locales/zh-TW.yaml:46,49` — 删除对应条目

**Step 1: 确认这两个 key 不再被任何代码引用**

Run: `grep -rn 'MsgTokenDeptQuotaInsufficient\|MsgTokenDeptQuotaExceedUser\|quota_insufficient\|quota_exceed_user' --include='*.go' --include='*.yaml' .`

Expected: 只在 `i18n/keys.go` 和 `i18n/locales/*.yaml` 中出现（controller 中的引用已在 Task 1-2 中移除）。

注意：`user.invite_quota_insufficient` 是不同的 key，不要误删。

**Step 2: 从 i18n/keys.go 中删除**

删除：
```go
	MsgTokenDeptQuotaExceedUser    = "token_dept.quota_exceed_user"
	MsgTokenDeptQuotaInsufficient  = "token_dept.quota_insufficient"
```

**Step 3: 从三个 locale yaml 文件中删除对应行**

- `i18n/locales/zh-CN.yaml` 删除 `token_dept.quota_exceed_user` 和 `token_dept.quota_insufficient` 行
- `i18n/locales/en.yaml` 删除同上
- `i18n/locales/zh-TW.yaml` 删除同上

**Step 4: 编译验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 编译通过

**Step 5: Commit**

```bash
git add i18n/keys.go i18n/locales/
git commit -m "chore(i18n): remove unused quota pre-validation message keys"
```

---

## Task 7: 前端 DiagnoseModal 增加额度警告展示

**Files:**
- Modify: `web/src/components/table/token-groups/modals/DiagnoseModal.jsx`

**Step 1: 在 WARNING_CONFIG 中添加新类型**

```js
const WARNING_CONFIG = {
  // ... existing entries ...
  dept_quota_exceeds_user: { color: 'orange', severity: 'warning' },
  token_quota_sum_exceeds_dept: { color: 'orange', severity: 'warning' },
};
```

**Step 2: 在 getWarningLabel 中添加新标签**

```js
  const getWarningLabel = (type) => {
    const labels = {
      // ... existing entries ...
      dept_quota_exceeds_user: t('部门总额度超出用户额度'),
      token_quota_sum_exceeds_dept: t('令牌额度总和超出部门限额'),
    };
    return labels[type] || type;
  };
```

**Step 3: 在 Modal 内容区域顶部添加部门级警告 Banner**

在 `{data && (` 块内、现有 Banner/Empty 之前，添加部门级警告展示：

```jsx
            {/* Dept-level quota warnings */}
            {data?.dept_warnings?.length > 0 && (
              <Banner
                type='warning'
                description={
                  <div>
                    {data.dept_warnings.map((w, idx) => (
                      <Tag key={idx} color={WARNING_CONFIG[w.type]?.color || 'orange'} size='small' style={{ marginRight: 8 }}>
                        {getWarningLabel(w.type)}
                      </Tag>
                    ))}
                  </div>
                }
                style={{ marginBottom: 16 }}
              />
            )}
```

**Step 4: Commit**

```bash
git add web/src/components/table/token-groups/modals/DiagnoseModal.jsx
git commit -m "feat(frontend): show dept quota warnings in DiagnoseModal"
```

---

## Task 8: 前端 DiagnoseAllModal 增加额度警告展示

**Files:**
- Modify: `web/src/components/table/token-groups/modals/DiagnoseAllModal.jsx`

**Step 1: 在 ISSUE_LABELS 中添加新类型**

```js
const ISSUE_LABELS = {
  // ... existing entries ...
  dept_quota_exceeds_user: { color: 'orange', label: '部门总额度超出用户额度' },
  token_quota_sum_exceeds_dept: { color: 'orange', label: '令牌额度总和超出部门限额' },
};
```

**Step 2: 更新 issueDepts 过滤逻辑**

当前 `issueDepts` 只看 `has_issues`，后端已在 `has_issues` 中包含了 dept_issues，所以过滤逻辑无需修改。

**Step 3: 在 Collapse.Panel 内容区域顶部展示部门级问题**

在每个 dept 的 `<List>` 之前，添加部门级问题展示：

```jsx
                      {dept.dept_issues?.length > 0 && (
                        <div style={{ marginBottom: 8 }}>
                          {dept.dept_issues.map((issue, idx) => {
                            const cfg = ISSUE_LABELS[issue] || { color: 'grey', label: issue };
                            return (
                              <Tag key={idx} color={cfg.color} size='small' style={{ marginRight: 8 }}>
                                {t(cfg.label)}
                              </Tag>
                            );
                          })}
                        </div>
                      )}
```

**Step 4: Commit**

```bash
git add web/src/components/table/token-groups/modals/DiagnoseAllModal.jsx
git commit -m "feat(frontend): show dept quota warnings in DiagnoseAllModal"
```

---

## Task 9: 前端 i18n 同步

**Files:**
- Modify: `web/src/i18n/locales/en.json`
- Modify: 其他语言文件（如有需要）

**Step 1: 添加新的翻译 key**

在 `web/src/i18n/locales/en.json` 中添加：

```json
"部门总额度超出用户额度": "Department total quota exceeds user quota",
"令牌额度总和超出部门限额": "Token quota sum exceeds department limit"
```

**Step 2: 运行 i18n 同步**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/web && bun run i18n:sync`

**Step 3: Commit**

```bash
git add web/src/i18n/
git commit -m "chore(i18n): add frontend translations for quota diagnostic warnings"
```

---

## Task 10: 最终验证

**Step 1: 后端编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 编译通过

**Step 2: 后端测试**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./controller/ -v`
Expected: 所有测试通过

**Step 3: 前端构建**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/web && bun run build`
Expected: 构建成功

**Step 4: 全量提交（如有遗漏）**

```bash
git add -A
git status
# 如有未提交的变更，补充 commit
```
