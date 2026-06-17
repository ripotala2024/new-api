# 实施计划：balance 扩展字段 + 鉴权修复

**Spec：** `docs/superpowers/specs/2026-06-17-balance-import-fields-design.md`

---

## Step 1 — migrations.go：CREATE TABLE 加新列

`Migrations()` 里的 `CREATE TABLE IF NOT EXISTS balance_target` 加 4 列：

```sql
user_id      INTEGER NOT NULL DEFAULT 0,
contact_type TEXT    NOT NULL DEFAULT '',
contact      TEXT    NOT NULL DEFAULT '',
invoice_type TEXT    NOT NULL DEFAULT ''
```

新部署直接建完整表；存量数据库走 Step 2 的条件迁移。

---

## Step 2 — store.go：ensureColumns + Target struct 扩展

**2a** `Target` struct 加字段：
```go
UserID       int64
ContactType  string
Contact      string
InvoiceType  string
```

**2b** 新增 `ensureColumns(db *sql.DB) error`：
```go
// PRAGMA table_info 检查 balance_target 是否缺新列，按需 ALTER TABLE ADD COLUMN
// 列名: user_id / contact_type / contact / invoice_type
```

在 `NewStore` 或首次使用前调用（在 feature.go 构造时调用）。

**2c** 所有 SQL 语句同步：`CreateTarget`、`GetTarget`、`UpdateTarget`、`queryTargets`。

---

## Step 3 — provider.go：鉴权 + 余额公式

```go
func QueryBalance(ctx context.Context, baseURL, sk string, userID int64) (float64, error)
```

- `Authorization: {sk}`（去 `Bearer ` 前缀）
- 新增 `New-Api-User: {strconv.FormatInt(userID, 10)}`
- 余额改为 `float64(rawQuota) / quotaPerUnit`
- 删除 `rawUsed > rawQuota` 校验

---

## Step 4 — poll_job.go：传 userID

`queryFn` 调用处加 `t.UserID`：
```go
bal, qErr := j.queryFn(ctx, t.BaseURL, t.SK, t.UserID)
```

同步 `queryFunc` 类型签名。

---

## Step 5 — handler.go：TargetView 脱敏 + CRUD 扩展

**5a** `TargetView` 改造：
- `BaseURL string json:"base_url"` → `BaseURLMasked string json:"base_url_masked"`
- 新增 `UserID`、`ContactType`、`Contact`、`InvoiceType`

**5b** `maskBaseURL(rawURL string) string`：解析 URL，保留 scheme，主机名只保留最后两段，其余替换为 `***`。

**5c** `targetReq` 加字段；`Create`/`Update` 同步写新列。

**5d** `test-connection` 端点：请求体加可选 `id int64`；`base_url`/`sk`/`user_id` 为零值时按 `id` 从库中补全。

---

## Step 6 — import.go：9列模板

```go
var importHeader = []string{
    "站点名称","接口地址","SK密钥","预警阈值","启用",
    "用户ID","联系方式","联系人","开票方式",
}
```

`parseRecords`：
- `rec[5]` 解析为 `int64 UserID`，空/非整数/≤0 → 该行报错
- `rec[6..8]` 直接存，不校验

`ImportRow` struct 加 `UserID`、`ContactType`、`Contact`、`InvoiceType`。

`importTemplateXLSX/CSV` 在表头行后加一行示例：
```
示例站 | https://example.com/ | sk-xxx | 50 | TRUE | 1 | 微信 | wxid_xxx | 在线
```

---

## Step 7 — ui/index.html

**7a 列表表格**：删除 `base_url` 列的渲染；`t.base_url` 改为 `t.base_url_masked`（站点URL 副标题仍显示打码后地址）。

**7b 详情展开行 `detailRow(t)`**：趋势图后追加：
```html
<!-- 仅当 contact_type/contact/invoice_type 至少一个非空时渲染 -->
<div class="detail-contact">
  联系方式: ${t.contact_type||'—'}  联系人: ${t.contact||'—'}  开票方式: ${t.invoice_type||'—'}
</div>
```

**7c 编辑 modal** 新增字段：
- `用户ID`（number，必填提示）
- `联系方式`（text + datalist: QQ/微信/手机/电报）
- `开票方式`（text + datalist: 在线/联系站长/对公）
- `联系人`（text）
- `站点地址` placeholder 改为"留空=保留现有值"

**7d `save()` / `openEdit()` / `openAdd()`** 同步读写新字段。

**7e `testConn()`** 发送请求时带 `id: currentEditId`。

**7f 导入 modal 提示文字** 同步为9列说明。

---

## Step 8 — 测试

| 文件 | 新增测试 |
|---|---|
| `provider_test.go` | `TestQueryBalance_NewAuth`（验证无Bearer+New-Api-User头） |
| `provider_test.go` | `TestQueryBalance_QuotaFormula`（used>quota 不再报错，余额=quota/unit）|
| `import_test.go` | `TestImportPreview_9Cols`（9列正常解析）|
| `import_test.go` | `TestImportPreview_MissingUserID`（缺 user_id 报错）|
| `import_test.go` | `TestImportPreview_InvalidUserID`（非整数 user_id 报错）|
| `store_test.go` | `TestEnsureColumns_Idempotent`（重复调用不报错）|

---

## Step 9 — 自测 & 收尾

```bash
go test ./internal/feature/balance/...
go build ./...
python ops-dev.py restart ops-site
```

验证：
1. 用 Remix 站（user_id=2）编辑后点测试连接 → 200
2. 重启后余额自动采集一轮 → 显示 ~$2485
3. 列表表格无 base_url 明文
4. 展开行显示联系信息
5. 下载模板 → 9列含示例行

---

## 执行顺序

```
Step 1 → Step 2 → Step 3 → Step 4  (后端核心，可以独立跑测试)
Step 5 → Step 6                     (handler + import)
Step 7                               (UI，无编译依赖)
Step 8 → Step 9                     (测试 + 验收)
```
