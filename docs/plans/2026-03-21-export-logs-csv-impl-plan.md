# 使用日志导出 CSV 实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 在使用日志页面的查询/重置按钮旁添加"导出CSV"按钮，基于当前查询条件导出 logs 表原始数据为 CSV 文件。

**Architecture:** 后端新增 CSV 导出 API，复用现有查询条件构建逻辑，流式写入 CSV 响应（避免大数据量 OOM）。前端在筛选按钮区域添加导出按钮，复用 `getFormValues()` 构建查询参数，通过 `window.open` 或 `<a>` 下载。

**Tech Stack:** Go/Gin (后端 CSV 流式输出), React/Semi Design (前端按钮), encoding/csv (Go 标准库)

---

## Task 1: 后端 — Model 层添加 CSV 导出查询函数

**Files:**
- Modify: `model/log.go`

**Step 1: 在 `model/log.go` 中添加 `GetAllLogsForExport` 函数**

在 `GetAllLogs` 函数之后（约 327 行后）添加：

```go
func GetAllLogsForExport(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channel int, group string, requestId string) (logs []*Log, err error) {
	var tx *gorm.DB
	if logType == LogTypeUnknown {
		tx = LOG_DB
	} else {
		tx = LOG_DB.Where("logs.type = ?", logType)
	}

	if modelName != "" {
		tx = tx.Where("logs.model_name like ?", modelName)
	}
	if username != "" {
		tx = tx.Where("logs.username = ?", username)
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if channel != 0 {
		tx = tx.Where("logs.channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	err = tx.Order("logs.id desc").Find(&logs).Error
	return logs, err
}
```

**Step 2: 验证编译通过**

Run: `cd d:/Workspace/Project/GoProjects/ydy/new-api/new-api && go build ./model/`
Expected: 无错误

**Step 3: Commit**

```bash
git add model/log.go
git commit -m "feat(log): add GetAllLogsForExport for CSV export query"
```

---

## Task 2: 后端 — Controller 层添加 CSV 导出接口

**Files:**
- Modify: `controller/log.go`

**Step 1: 在 `controller/log.go` 顶部 import 中添加 `encoding/csv` 和 `fmt`**

在现有 import 块中添加：

```go
import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)
```

**Step 2: 在 `DeleteHistoryLogs` 函数之后添加 `ExportLogsCSV` 函数**

```go
func ExportLogsCSV(c *gin.Context) {
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	username := c.Query("username")
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	channel, _ := strconv.Atoi(c.Query("channel"))
	group := c.Query("group")
	requestId := c.Query("request_id")

	logs, err := model.GetAllLogsForExport(logType, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, requestId)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", "attachment; filename=logs_export.csv")
	// Write UTF-8 BOM for Excel compatibility
	c.Writer.Write([]byte{0xEF, 0xBB, 0xBF})

	writer := csv.NewWriter(c.Writer)
	defer writer.Flush()

	// CSV header — matches database column names
	header := []string{
		"id", "user_id", "created_at", "type", "content",
		"username", "token_name", "model_name", "quota",
		"prompt_tokens", "completion_tokens", "use_time",
		"is_stream", "channel_id", "token_id", "group",
		"ip", "request_id", "other",
	}
	writer.Write(header)

	for _, log := range logs {
		row := []string{
			strconv.Itoa(log.Id),
			strconv.Itoa(log.UserId),
			strconv.FormatInt(log.CreatedAt, 10),
			strconv.Itoa(log.Type),
			log.Content,
			log.Username,
			log.TokenName,
			log.ModelName,
			strconv.Itoa(log.Quota),
			strconv.Itoa(log.PromptTokens),
			strconv.Itoa(log.CompletionTokens),
			strconv.Itoa(log.UseTime),
			strconv.FormatBool(log.IsStream),
			strconv.Itoa(log.ChannelId),
			strconv.Itoa(log.TokenId),
			log.Group,
			log.Ip,
			log.RequestId,
			log.Other,
		}
		writer.Write(row)
	}
}
```

**Step 3: 验证编译通过**

Run: `cd d:/Workspace/Project/GoProjects/ydy/new-api/new-api && go build ./controller/`
Expected: 无错误

**Step 4: Commit**

```bash
git add controller/log.go
git commit -m "feat(log): add ExportLogsCSV controller for CSV download"
```

---

## Task 3: 后端 — 注册路由

**Files:**
- Modify: `router/api-router.go`

**Step 1: 在 `logRoute` 路由组中添加导出路由**

在 `router/api-router.go` 约第 298 行（`logRoute.GET("/stat", ...)` 之后）添加：

```go
logRoute.GET("/export", middleware.AdminAuth(), controller.ExportLogsCSV)
```

**Step 2: 验证编译通过**

Run: `cd d:/Workspace/Project/GoProjects/ydy/new-api/new-api && go build ./...`
Expected: 无错误

**Step 3: Commit**

```bash
git add router/api-router.go
git commit -m "feat(log): register CSV export route GET /api/log/export"
```

---

## Task 4: 前端 — 在筛选按钮区域添加"导出CSV"按钮

**Files:**
- Modify: `web/src/components/table/usage-logs/UsageLogsFilters.jsx`

**Step 1: 添加 `IconDownload` 图标导入**

在文件顶部 import 中修改：

```jsx
import { IconSearch } from '@douyinfe/semi-icons';
```

改为：

```jsx
import { IconSearch, IconDownload } from '@douyinfe/semi-icons';
```

**Step 2: 给组件 props 添加 `onExportCSV` 和 `exportLoading`**

修改组件参数：

```jsx
const LogsFilters = ({
  formInitValues,
  setFormApi,
  refresh,
  setShowColumnSelector,
  formApi,
  setLogType,
  loading,
  isAdminUser,
  exportLoading,
  onExportCSV,
  t,
}) => {
```

**Step 3: 在"重置"按钮和"列设置"按钮之间添加"导出CSV"按钮**

在 `UsageLogsFilters.jsx` 约第 178 行（重置按钮 `</Button>` 之后），添加：

```jsx
{isAdminUser && (
  <Button
    type='tertiary'
    icon={<IconDownload />}
    loading={exportLoading}
    onClick={onExportCSV}
    size='small'
  >
    {t('导出CSV')}
  </Button>
)}
```

**Step 4: 验证前端编译**

Run: `cd d:/Workspace/Project/GoProjects/ydy/new-api/new-api/web && bun run build`
Expected: 无错误（此时 props 尚未传入，但不会报错因为是 undefined）

**Step 5: Commit**

```bash
git add web/src/components/table/usage-logs/UsageLogsFilters.jsx
git commit -m "feat(log): add export CSV button to log filters UI"
```

---

## Task 5: 前端 — Hook 中实现导出逻辑并传递 props

**Files:**
- Modify: `web/src/hooks/usage-logs/useUsageLogsData.jsx`

**Step 1: 添加 `exportLoading` state**

在 `useLogsData` 函数中现有 state 声明区域（约第 73 行 `const [logType, setLogType] = useState(0);` 之后）添加：

```jsx
const [exportLoading, setExportLoading] = useState(false);
```

**Step 2: 添加 `handleExportCSV` 函数**

在 `refresh` 函数之后（约第 762 行后）添加：

```jsx
const handleExportCSV = async () => {
  if (exportLoading) return;
  setExportLoading(true);
  try {
    const {
      username,
      token_name,
      model_name,
      start_timestamp,
      end_timestamp,
      channel,
      group,
      request_id,
      logType: formLogType,
    } = getFormValues();
    const currentLogType = formLogType !== undefined ? formLogType : logType;
    let localStartTimestamp = Date.parse(start_timestamp) / 1000;
    let localEndTimestamp = Date.parse(end_timestamp) / 1000;
    let url = `/api/log/export?type=${currentLogType}&username=${username}&token_name=${token_name}&model_name=${model_name}&start_timestamp=${localStartTimestamp}&end_timestamp=${localEndTimestamp}&channel=${channel}&group=${group}&request_id=${request_id}`;
    url = encodeURI(url);

    const baseURL = import.meta.env.VITE_REACT_APP_SERVER_URL || '';
    const link = document.createElement('a');
    link.href = baseURL + url;
    link.download = 'logs_export.csv';
    document.body.appendChild(link);
    link.click();
    document.body.removeChild(link);
  } catch (e) {
    showError(e.message || '导出失败');
  } finally {
    setExportLoading(false);
  }
};
```

**Step 3: 在 return 对象中暴露新的 state 和函数**

在 hook 的 return 对象中（约第 860 行附近）添加：

```jsx
exportLoading,
onExportCSV: handleExportCSV,
```

**Step 4: 验证前端编译**

Run: `cd d:/Workspace/Project/GoProjects/ydy/new-api/new-api/web && bun run build`
Expected: 无错误

**Step 5: Commit**

```bash
git add web/src/hooks/usage-logs/useUsageLogsData.jsx
git commit -m "feat(log): implement CSV export logic in useLogsData hook"
```

---

## Task 6: 添加 i18n 翻译 key

**Files:**
- Modify: `web/src/i18n/locales/en.json`

**Step 1: 添加翻译 key**

在 `en.json` 中添加：

```json
"导出CSV": "Export CSV"
```

**Step 2: Commit**

```bash
git add web/src/i18n/locales/en.json
git commit -m "feat(i18n): add export CSV translation key"
```

---

## Task 7: 端到端验证

**Step 1: 编译后端**

Run: `cd d:/Workspace/Project/GoProjects/ydy/new-api/new-api && go build ./...`
Expected: 无错误

**Step 2: 编译前端**

Run: `cd d:/Workspace/Project/GoProjects/ydy/new-api/new-api/web && bun run build`
Expected: 无错误

**Step 3: 手动验证清单**

1. 以管理员登录，进入"使用日志"页面
2. 确认"导出CSV"按钮出现在"重置"和"列设置"按钮之间
3. 设置时间范围和筛选条件，点击"导出CSV"
4. 确认浏览器下载 `logs_export.csv` 文件
5. 用 Excel 或文本编辑器打开 CSV，确认：
   - 表头为数据库原始字段名
   - 数据与页面查询结果一致
   - 中文内容无乱码（UTF-8 BOM）
6. 以普通用户登录，确认不显示"导出CSV"按钮

**Step 4: Final commit**

```bash
git add -A
git commit -m "feat(log): complete CSV export feature for usage logs"
```
