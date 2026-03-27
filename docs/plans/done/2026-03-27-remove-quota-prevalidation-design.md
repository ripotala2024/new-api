# 移除部门/令牌额度预校验 + 诊断增强

日期：2026-03-27

## 背景

当前在创建/更新部门和令牌时，系统会预校验额度是否超出上级限额：
- 创建/更新部门时：检查部门额度是否超出用户总额度（`checkTokenDeptQuota`）
- 创建/更新令牌时：检查令牌额度是否超出部门剩余可分配额度（`checkTokenQuotaInDept`）

这些预校验在实际使用中增加了管理负担，而运行时（API 调用时）已有完整的三层额度消费限制（用户→部门→令牌），超额时调用会被拒绝。因此预校验是冗余的。

## 方案

移除配置时的预校验，将额度健康检测迁移到诊断报告中。

## 变更清单

### 1. 后端：移除预校验

**controller/token_dept.go**：
- `CreateTokenDept`：移除 `checkTokenDeptQuota` 调用（第63-68行）
- `UpdateTokenDept`：移除 `checkTokenDeptQuota` 调用（第117-122行）
- 删除 `checkTokenDeptQuota` 函数（第251-264行）

**controller/token.go**：
- `AddToken`：移除 `checkTokenQuotaInDept` 调用（第209-215行）
- `UpdateToken`：移除 `checkTokenQuotaInDept` 调用（第333-339行）
- 删除 `checkTokenQuotaInDept` 函数（第375-392行）

### 2. 后端：诊断增强

在 `DiagnoseTokenDept` 和 `DiagnoseAllTokenDepts` 中新增两项额度检测：

| 检测项 | 类型 | 说明 |
|--------|------|------|
| `dept_quota_exceeds_user` | 部门级 | 部门总额度 > 用户剩余额度 |
| `token_quota_sum_exceeds_dept` | 部门级 | 部门下令牌额度总和 > 部门限额 |

`diagnoseResponse` 结构体新增：
```go
DeptWarnings []diagnoseWarning `json:"dept_warnings"`
```

### 3. 前端：DiagnoseModal 展示额度警告

- `WARNING_CONFIG` 增加两个新类型（orange/warning 级别）
- `getWarningLabel` 增加对应中文标签
- 部门级 warning 在令牌表格上方以 Banner 形式展示

### 4. 清理

- 确认后移除不再使用的 i18n key：`MsgTokenDeptQuotaInsufficient`、`MsgTokenDeptQuotaExceedUser`
- 更新相关测试用例

## 不变更

- 运行时额度消费限制（`service/quota_dept.go` 中的 `PreConsumeTokenQuota`）保持不变
- 其他诊断检测项（模型权限相关）保持不变
