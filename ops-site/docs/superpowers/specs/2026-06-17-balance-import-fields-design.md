# Balance 监控站点扩展字段 & 鉴权修复 设计文档

**日期：** 2026-06-17  
**范围：** ops-site `internal/feature/balance/`

---

## 1. 背景与目标

当前余额监控 feature 存在三个问题：

1. **401 鉴权失败**：provider 加了 `Bearer ` 前缀，且缺 `New-Api-User` 头；new-api 要求 `Authorization: {token}`（无前缀）+ `New-Api-User: {userID}`。
2. **余额公式错误**：当前算 `(quota - used_quota) / 500000`，但 `quota` 本身就是剩余余额，应为 `quota / 500000`。
3. **缺少关联信息字段**：无用户ID（采集鉴权必需）、联系方式、联系人、开票方式等业务字段。

另有保密需求：`base_url` 在列表和编辑页面需脱敏，不得明文展示。

---

## 2. 数据模型

### 2.1 balance_target 新增列

```sql
ALTER TABLE balance_target ADD COLUMN user_id      INTEGER NOT NULL DEFAULT 0;
ALTER TABLE balance_target ADD COLUMN contact_type TEXT    NOT NULL DEFAULT '';
ALTER TABLE balance_target ADD COLUMN contact      TEXT    NOT NULL DEFAULT '';
ALTER TABLE balance_target ADD COLUMN invoice_type TEXT    NOT NULL DEFAULT '';
```

| 列 | 类型 | 语义 |
|---|---|---|
| `user_id` | INTEGER NOT NULL DEFAULT 0 | new-api 用户 ID，鉴权 `New-Api-User` 头的值，必填（>0） |
| `contact_type` | TEXT | 联系方式类型，建议 QQ/微信/手机/电报，不强校验 |
| `contact` | TEXT | 联系人账号/号码，自由文本 |
| `invoice_type` | TEXT | 开票方式，建议 在线/联系站长/对公，不强校验 |

### 2.2 迁移策略

localstore 每次进程启动重跑全部 `Migrations()` DDL，`ALTER TABLE ADD COLUMN` 不幂等，重复执行报 "duplicate column" 导致服务启不来。

**方案：条件迁移**
- `Migrations()` 保留 `CREATE TABLE IF NOT EXISTS`（新部署走此路径，含全部新列）
- balance `Store.ensureColumns()` 在构造时通过 `PRAGMA table_info(balance_target)` 检测缺失列，按需执行 `ALTER TABLE ADD COLUMN`，已存在则跳过。

---

## 3. provider 鉴权与余额修复

### 3.1 QueryBalance 签名变更

```go
func QueryBalance(ctx context.Context, baseURL, sk string, userID int64) (float64, error)
```

### 3.2 请求头修复

```
Authorization: {sk}          // 去掉 Bearer 前缀
New-Api-User: {userID}       // 新增，必须等于令牌所属用户 ID
```

### 3.3 余额公式修复

```go
// 修复前（错误）
balance = (quota - used_quota) / quotaPerUnit

// 修复后（正确）
balance = quota / quotaPerUnit
```

`quota` 是 new-api 返回的当前剩余额度，`used_quota` 是独立的累计消费统计，两者无直接关联。

### 3.4 校验规则调整

删除 `used_quota > quota` 校验（基于错误语义假设）。保留：
- `success` 字段为 true
- `quota >= 0`
- `quota <= maxRawQuota`

---

## 4. 导入模板与解析

### 4.1 模板列（共9列）

```
站点名称 | 接口地址 | SK密钥 | 预警阈值 | 启用 | 用户ID | 联系方式 | 联系人 | 开票方式
```

### 4.2 字段校验

| 字段 | 规则 |
|---|---|
| 站点名称 | 非空，唯一键（upsert） |
| 接口地址 | 非空 |
| SK密钥 | upsert 时空值=保留原 SK |
| 预警阈值 | 合法 float64 |
| 启用 | 1/TRUE/true=启用，其他=禁用 |
| **用户ID** | **必填，正整数，否则该行报错** |
| 联系方式 | 不校验，建议值 QQ/微信/手机/电报 |
| 联系人 | 不校验 |
| 开票方式 | 不校验，建议值 在线/联系站长/对公 |

### 4.3 预览表格脱敏

- `接口地址` 列：仅显示打码后地址（见 §5.1）
- `SK密钥` 列：维持尾4位打码（现有逻辑）

---

## 5. UI 变更

### 5.1 base_url 脱敏规则

后端 handler 在构造 `TargetView` 时生成 `base_url_masked`，原 `base_url` 字段从 API 响应移除。

打码规则：解析 URL，保留 scheme + 主域名（仅最后两段），其余主机名部分替换为 `***`。
例：`https://cn.api.internal` → `https://***.internal`；`https://www.remixcodes.com/` → `https://***.com`。

### 5.2 列表表格

- **删除** `base_url` 列（不渲染，不下发明文）
- `TargetView.BaseURL` 改为 `BaseURL_Masked string json:"base_url_masked"`

### 5.3 详情展开行

在趋势图下方追加联系信息行，仅当至少一个字段非空时渲染：

```
联系方式: 微信  联系人: xxxxxxx  开票方式: 在线
```

### 5.4 编辑 modal

新增/调整字段：

| 字段 | 控件 | 规则 |
|---|---|---|
| 站点地址 | text input | 留空=保留现有值（与 SK 一致）；placeholder 说明当前已脱敏 |
| 用户ID | number input | 必填，>0 |
| 联系方式 | text + `<datalist>` | 建议值 QQ/微信/手机/电报 |
| 联系人 | text input | 自由文本 |
| 开票方式 | text + `<datalist>` | 建议值 在线/联系站长/对公 |

布局：用户ID 独占一行；联系方式+开票方式 并排一行（`fg-row`）；联系人独占一行。

### 5.5 测试连接端点增强

`POST /api/test-connection` 新增可选字段 `id`。当 `base_url`/`sk`/`user_id` 为空时，从库中按 `id` 取对应字段补全，再发起查询。让编辑时不重填地址也能测试。

---

## 6. 测试覆盖

| 测试 | 文件 | 要点 |
|---|---|---|
| `TestQueryBalance_NewAuth` | provider_test.go | 验证无 Bearer 前缀 + New-Api-User 头 |
| `TestQueryBalance_QuotaFormula` | provider_test.go | quota=100, used=200 → balance=100/500000（不再报错）|
| `TestImportPreview_9Cols` | import_test.go | 9列模板正常解析 |
| `TestImportPreview_MissingUserID` | import_test.go | user_id 为空报行错误 |
| `TestImportPreview_InvalidUserID` | import_test.go | user_id 非整数报行错误 |
| `TestEnsureColumns_Idempotent` | store_test.go | 重复调用不报错 |

---

## 7. 变更文件清单

```
internal/feature/balance/
├── migrations.go          — CREATE TABLE 加新列
├── store.go               — Target struct 加字段；ensureColumns()；CRUD 同步
├── provider.go            — 签名加 userID；去 Bearer；余额公式；删 used>quota 校验
├── poll_job.go            — queryFn 调用传 userID
├── handler.go             — TargetView 脱敏；targetReq 加字段；test-connection 增强
├── import.go              — importHeader 加4列；parseRecords 加字段；user_id 校验
├── import_test.go         — 新增测试
├── store_test.go          — ensureColumns 测试
├── provider_test.go       — 鉴权/公式测试
└── ui/index.html          — 编辑 modal、详情行、列表列
```
