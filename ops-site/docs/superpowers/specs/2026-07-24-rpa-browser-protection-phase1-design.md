# RPA 浏览器保护机制 Phase 1 设计

**日期**：2026-07-24  
**范围**：ops-site RPA 余额抓取自愈能力第1阶段  
**状态**：已批准，待实现

---

## 背景

当前 RPA 余额抓取依赖用户在 browser-rpa 容器里手工登录并保持标签常驻。两类高频故障：

1. 标签被误关/容器重启后页面丢失 → 已有 `openRPATab` 兜底（直接打开配置 URL）
2. 登录态过期 → 已有 `auth-expired` 错误识别

本阶段补3项能力，覆盖剩余主要故障场景：
- DOM 型站点（deepseek/kimi）页面不刷新导致数据陈旧
- 配置 URL 过期/错误时无备用来源
- 遇到验证码时无告警，运营不知道要去手动登录

---

## Phase 1 实现范围

### 1. DOM 型站点抓取前刷新页面

**问题**：deepseek/kimi 读页面渲染值，页面停留过久显示旧数据。  
**方案**：适配器加 `ReloadBeforeExtract bool` 字段，标记需要刷新的站点；抓取前执行 `Page.reload` + 等待加载完毕。

**涉及文件**：
- `internal/feature/datasource/rpa_adapter.go` — 结构体加字段，deepseek/kimi 置 true
- `internal/feature/datasource/rpa_cdp.go` — 新增 `reloadAndWait`，`queryRPABalance` 调用点插入

**`reloadAndWait` 实现**：
1. 发送 CDP `Page.reload`（ignoreCache: false）
2. 轮询 `document.readyState === 'complete'`，每500ms一次，最多10s
3. 超时则记录警告但不中断后续抓取（页面可能部分加载即可读数）

### 2. 收藏夹作为 URL 备用来源

**问题**：配置的 balanceURL 可能过期/写错，且运营希望通过浏览器书签维护正确URL。  
**方案**：`findRPATab` 未命中时，先从 Chromium bookmarks 文件里找匹配 host 的书签 URL，有则优先；找不到再用配置 URL。

**书签文件位置**：
- 容器内：`/profile/Default/Bookmarks`（`./profiles` volume 挂载）
- 本地 compose：`./profiles/Default/Bookmarks`
- k8s：由 `OPS_RPA_BOOKMARKS_PATH` 环境变量配置，默认空（跳过，向后兼容）

**新增函数 `findFromBookmarks(path, balanceURL) string`**：
- 读并解析 Chromium bookmarks JSON（roots → bookmark_bar/other/synced 树）
- 递归搜索所有书签节点，找 `url` 字段的 host 匹配 balanceURL 的 host
- 返回第一个匹配的完整书签 URL；文件不存在/解析失败静默返回空串

**调用顺序**（`queryRPABalance` 里）：
```
1. findRPATab          → 命中则直接用
2. findFromBookmarks   → 有书签URL → openRPATab(bookmarkURL)
3. openRPATab(configURL) → 无书签URL的兜底
```

**涉及文件**：
- `internal/feature/datasource/rpa_cdp.go` — 新增 `findFromBookmarks`，修改 `queryRPABalance`
- `internal/shell/config/config.go` — 加 `RPABookmarksPath string` 字段（`OPS_RPA_BOOKMARKS_PATH`）

### 3. 验证码检测 + 钉钉告警

**问题**：部分站点（已确认：opencrow 有腾讯验证码 `tencent-captcha-dy`）登录时弹验证码，系统无感知，运营不知道要去手动登录。  
**方案**：`openRPATab` 检测到登录页后，进一步扫描验证码 DOM，有则返回哨兵错误；`pollTarget` 捕获后发钉钉通知。

**验证码检测 JS**：
```js
!!document.querySelector(
  '[class*="captcha"],[class*="recaptcha"],[class*="turnstile"],' +
  '[class*="verify"],[class*="slide-verify"],[class*="tencent-captcha"],' +
  'iframe[src*="captcha"],iframe[src*="recaptcha"]'
)
```

**哨兵错误类型**（新增）：
```go
type RPACaptchaError struct { SiteURL string }
func (e RPACaptchaError) Error() string {
    return fmt.Sprintf("rpa: 登录页检测到验证码，需人工登录（%s）", e.SiteURL)
}
```

**`balance_job.go` pollTarget 改动**：
```go
var captchaErr RPACaptchaError
if errors.As(qErr, &captchaErr) && j.notify != nil {
    j.notify.Send(ctx, alert.CaptchaMarkdown(t.Name, captchaErr.SiteURL))
}
// 继续写 ok=false history，不影响其他 target
```

**新增 `alert.CaptchaMarkdown(name, url string) string`**：
```
⚠️ RPA 登录验证码告警
渠道：{name}
余额页：{url}
检测到验证码，请登录 browser-rpa 的 noVNC 界面手动完成登录。
```
（ops-site 不持有 noVNC 公网地址，运营知晓入口；如需在通知里带地址，后续可加 `OPS_RPA_NOVNC_URL` 环境变量。）

**涉及文件**：
- `internal/feature/datasource/rpa_cdp.go` — 新增 `RPACaptchaError`，`openRPATab` 加验证码检测分支
- `internal/feature/datasource/balance_job.go` — pollTarget 加 `errors.As` 判断
- `internal/feature/alert/alert.go` — 新增 `CaptchaMarkdown`

---

## 文件改动清单

| 文件 | 改动类型 | 说明 |
|------|---------|------|
| `rpa_adapter.go` | 修改 | 结构体加 `ReloadBeforeExtract`；deepseek/kimi 置 true |
| `rpa_cdp.go` | 修改 | 新增 `reloadAndWait`/`findFromBookmarks`/`RPACaptchaError`；改 `queryRPABalance`/`openRPATab` |
| `balance_job.go` | 修改 | pollTarget 加 `errors.As(RPACaptchaError)` 分支 |
| `alert/alert.go` | 修改 | 新增 `CaptchaMarkdown` |
| `shell/config/config.go` | 修改 | 加 `RPABookmarksPath` 字段 |

---

## 不在 Phase 1 范围内

- 自动点击登录按钮（探查发现多数站点会话自恢复，少数（claudecn）留 Phase 2 观察后决定）
- 每站点定制登录选择器
- 登录流程自动化（填账号密码）

---

## Phase 2（后续）

根据 Phase 1 实际运行情况，对确实频繁需要点登录按钮的站点（目前候选：claudecn），适配器加 `LoginButtonSelector string`；`openRPATab` 在检测到登录页且无验证码时尝试 JS click，等跳转后重新匹配余额页。

---

## 测试策略

- `findFromBookmarks`：单元测试（mock 书签文件内容，覆盖命中/未命中/文件不存在/格式错误）
- `reloadAndWait`：真机手动测试（验证 deepseek/kimi 刷新后抓到最新值）
- `RPACaptchaError`/钉钉通知：单元测试 mock `rpaFn` 返回 `RPACaptchaError`，断言 notify 被调用
- `findFromBookmarks` + `openRPATab` 集成：可用 `//go:build manual` 测试
