# ops-site QA TODOs — 2026-06-06

## 已修复

### ✅ `scripts/check_no_automigrate.sh` 误伤测试文件 (P2)
- 已修复：`grep --exclude='*_test.go'`
- 验证：`bash scripts/build.sh` 全流程通过

### ✅ `scripts/check_audit_before_write.sh` over-aggressive (P2)
- 原实现按 `/(adminclient|sqlexecclient|providerclient)/` 字符串匹配，把所有合法的非主站 net/http 用法（modeltestclient/alert channels/cron probe/auth middleware）都标违规
- 已重写为**结构化白名单**：列举所有合法目录路径并附意图说明，新增 net/http 用法须先扩白名单
- 验证：`bash scripts/build.sh` 全流程通过，仍能拦截 adminclient 之外的违规写主站

## P3

### 后端 `/api/v1/tokens` page/page_size 设 default
- **位置**：`ops-site/internal/handler/token/...` 里的 `TokenQueryParams` struct
- **建议 patch**：把 `binding:"required"` 改成 `binding:"omitempty"` + 显式 default
  ```go
  Page     int `form:"page" binding:"omitempty,gte=1"`
  PageSize int `form:"page_size" binding:"omitempty,gte=1,lte=100"`
  ```
  在 handler 里：
  ```go
  if req.Page == 0 { req.Page = 1 }
  if req.PageSize == 0 { req.PageSize = 20 }
  ```
- **影响范围**：仅 OpenAPI/curl 体验，不影响 UI（前端总是显式传）

## 加固（可选）

### 把 `apiFetch` 设为唯一入口，未来阻止裸 fetch
- 加 ESLint rule 或 grep guard `scripts/check_no_bare_fetch.sh`：
  - 扫 `ops-site/web/src/**/*.{ts,tsx}` 里裸 `fetch(`
  - 例外：`lib/apiFetch.ts`（实现处）+ `routes/dashboard/index.tsx` 调 `/health` 那个无鉴权场景
- 类似的 `axios` 裸用守门 → 强制走 `lib/http.ts`

### W1 占位页跟进
- `/sql-templates`（架构里在 W1 已知未实现）
