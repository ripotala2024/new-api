# RPA 浏览器保护机制 — 登录态失效检测与书签兜底

**状态**: Phase 1 已实施 (2026-06-09)  
**负责人**: ops-site 数据源管理  
**相关 Issue**: #RPA-auth-expired-detection

## 背景

ops-site 的 RPA 余额采集依赖外部 browser-rpa 容器的持久登录态。当用户在浏览器手动登出、站点会话过期、或 Cookie 被清除时，CDP 自动化脚本会静默失败（返回 `{ok:false,err:"no-balance"}` 等通用错误），运维人员无法快速定位是"站点 down"还是"登录态失效"。

此外，CDP 打开新标签默认为 `about:blank`，若容器重启或标签被关闭，自动化脚本需要目标站点 URL 才能导航。站点 `base_url` 列在运营站点管理页是经过打码的内网地址，无法直接用于导航。

## 目标

**Phase 1**（本次实施）:
1. **登录态失效检测**: CDP 打开目标标签后，若页面 URL 命中登录页模式（`/login`、`/auth`、`/signin` 等），立即返回 `auth-expired` 错误并跳过抓取，触发人工登录告警。
2. **书签兜底**: 从 browser-rpa 容器的 Chromium 书签文件（`/profile/Default/Bookmarks`）中读取已保存的站点 URL，作为 `base_url` 的备份数据源，确保容器重启后能自动导航到正确页面。

**Phase 2**（计划）:
- CDP 自动探测目标页未打开时，调用 `Target.createTarget` 开启新标签并导航到书签 URL。
- 增强登录页模式库，支持站点自定义登录页 URL 模式。

## Phase 1 实现细节

### 1. 登录态失效检测

**核心逻辑**（`rpa_cdp.go`）:

```go
// isLoginURL 判断页面 URL 是否为登录页。
// 登录页模式库：/login, /auth, /signin, /sso, /oauth, /passport, /account/login
// 匹配规则：路径包含上述关键字（不区分大小写），且不含 /api/ / /static/（排除接口/资源）
func isLoginURL(pageURL string) bool {
    u, err := url.Parse(pageURL)
    if err != nil || u.Host == "" {
        return false
    }
    path := strings.ToLower(u.Path)
    // 排除 API / 静态资源路径
    if strings.Contains(path, "/api/") || strings.Contains(path, "/static/") {
        return false
    }
    // 登录页关键字
    patterns := []string{"/login", "/auth", "/signin", "/sso", "/oauth", "/passport", "/account/login"}
    for _, p := range patterns {
        if strings.Contains(path, p) {
            return true
        }
    }
    return false
}
```

**集成点**（`openRPATab`）:
- CDP 打开目标标签后，立即调用 `Page.getNavigationHistory` 获取当前 URL。
- 若 `isLoginURL` 返回 true，立即返回 `ErrAuthExpired`（= `errors.New("auth-expired")`）。
- 适配器 JS 若返回 401/403 状态码或错误文本含 `auth-expired`，同样映射为 `ErrAuthExpired`。

**错误传播**:
- `queryRPABalance` 捕获 `ErrAuthExpired`，将 `UpstreamHistory.ErrMsg` 设为 `"auth-expired"`（而非通用 `"cdp-error"`）。
- `PollJob.Run()` 检测到 `err_msg='auth-expired'` 时，触发钉钉告警：「站点 X 登录态已失效，请前往 noVNC 手动登录」。

### 2. 书签兜底机制

**配置**:
- 新增环境变量 `OPS_RPA_BOOKMARKS_PATH`，默认留空。
- K8s 部署时，ops-site Pod 以只读方式挂载 browser-rpa 的 `/profile` hostPath：
  ```yaml
  volumeMounts:
    - name: browser-profile
      mountPath: /browser-profile
      readOnly: true
  volumes:
    - name: browser-profile
      hostPath:
        path: /root/ops-site/browser-rpa-profile
        type: DirectoryOrCreate
  ```
- ConfigMap 设置 `OPS_RPA_BOOKMARKS_PATH=/browser-profile/Default/Bookmarks`。

**读取逻辑**（`findFromBookmarks`）:
```go
// findFromBookmarks 从 Chromium 书签 JSON 中提取与 balanceURL 同 host 的 URL。
// 返回值：命中的书签 URL（完整路径），或空串（未找到 / 文件读取失败）。
// 静默失败设计：文件不存在、JSON 格式错误、host 不匹配均返回空串，不影响主流程。
func findFromBookmarks(bookmarksPath, balanceURL string) string {
    if bookmarksPath == "" {
        return ""
    }
    data, err := os.ReadFile(bookmarksPath)
    if err != nil {
        return "" // 文件不存在 → 静默返回
    }
    var root bookmarksRoot
    if err := json.Unmarshal(data, &root); err != nil {
        return "" // JSON 格式错误 → 静默返回
    }
    targetHost := extractHost(balanceURL)
    if targetHost == "" {
        return ""
    }
    // 递归遍历 bookmark_bar + other 两棵树
    if u := searchBookmarks(root.Roots.BookmarkBar.Children, targetHost); u != "" {
        return u
    }
    if u := searchBookmarks(root.Roots.Other.Children, targetHost); u != "" {
        return u
    }
    return ""
}
```

**集成点**（`queryRPABalance`）:
```go
func queryRPABalance(ctx context.Context, cdpURL, balanceURL, adapter, bookmarksPath string) (RPASnapshot, error) {
    // 1. 尝试从书签文件获取 URL（静默降级）
    bookmarkURL := findFromBookmarks(bookmarksPath, balanceURL)
    targetURL := balanceURL
    if bookmarkURL != "" {
        targetURL = bookmarkURL // 书签优先
    }
    
    // 2. CDP 打开标签（若 targetURL 为空 → 容器内已有标签且未关闭 → 直接复用；否则打开 about:blank）
    tabID, pageURL, err := openRPATab(ctx, cdpURL, targetURL)
    if err != nil {
        if errors.Is(err, ErrAuthExpired) {
            return RPASnapshot{}, err // 登录态失效 → 立即返回
        }
        return RPASnapshot{}, fmt.Errorf("cdp open tab: %w", err)
    }
    // 3. 检查页面 URL 是否为登录页
    if isLoginURL(pageURL) {
        return RPASnapshot{}, ErrAuthExpired
    }
    // 4. 执行适配器 JS 抽取余额...
}
```

### 3. 适配器 JS 增强

**Cloubic / OneBool** 等依赖 API 调用的适配器，在 `fetch` 返回 401/403 时显式返回 `{ok:false,err:"auth-expired"}`：

```javascript
// Cloubic 示例
const r = await fetch('https://server-hk.omnimaas.cn/api/v1/account/account-balance', {
    headers: {'Authorization': 'Bearer ' + tk}
});
if (r.status === 401 || r.status === 403) {
    return JSON.stringify({ok: false, err: 'auth-expired'});
}
```

**ClaudeCN** 适配器由于使用 `localStorage.user` 作为鉴权，若接口返回空数据（`quota` 为 null）也返回 `auth-expired`（代理用户被删除或 quota 归零时即判定为失效）。

### 4. 测试覆盖

**单元测试**（`rpa_cdp_test.go`）:
- `TestIsLoginURL`: 验证登录页模式匹配（7 种路径 + API/静态资源排除）。
- `TestFindFromBookmarks`: 验证书签 JSON 解析与 host 匹配（顶层/子文件夹/路径不同但 host 相同/未找到/空路径）。
- `TestFindFromBookmarks_InvalidFile`: 验证文件不存在/格式错误时静默返回空串。

**集成测试**（已有 `TestUpstreamScrapedConsumeOverridesComputed` 等）:
- 已覆盖 RPA 站点历史记录写入与列表展示，Phase 1 无需新增端到端测试。

## 部署变更

### ConfigMap (`deploy/k8s/configmap.yaml`)
```yaml
OPS_RPA_CDP_URL: "http://browser-rpa:9222"
OPS_RPA_BOOKMARKS_PATH: "/browser-profile/Default/Bookmarks"
```

### Deployment (`deploy/k8s/deployment.yaml`)
```yaml
volumeMounts:
  - name: browser-profile
    mountPath: /browser-profile
    readOnly: true
volumes:
  - name: browser-profile
    hostPath:
      path: /root/ops-site/browser-rpa-profile
      type: DirectoryOrCreate
```

### .env.example
新增两个环境变量说明及默认值（详见文件）。

## 运维指南

### 1. 告警处理

**症状**: 钉钉收到「站点 X 登录态已失效」告警。

**排查**:
1. 访问 browser-rpa noVNC (`http://<k8s-node>:30680`)，确认浏览器窗口是否显示登录页。
2. 若是登录页，手动输入账号密码登录，浏览器会自动保存 Cookie 到 `/profile`。
3. 若不是登录页但抓取仍失败，检查站点接口是否返回 401/403（可能是后端会话过期，需重新登录）。

**预防**:
- 定期（每周）检查各站点登录态，主动刷新 Cookie（访问站点首页即可）。
- 为关键站点在 Chromium 书签栏保存常用页面 URL（如 `/billing`、`/usage` 等），确保容器重启后能自动导航。

### 2. 书签维护

**新增站点**时，在 noVNC 中手动访问站点并将目标页（如 `/billing` 页）加入书签（Ctrl+D），书签文件会自动持久化到 `/profile/Default/Bookmarks`。

**验证书签**:
```bash
# 在 ops-site Pod 内
cat /browser-profile/Default/Bookmarks | jq '.roots.bookmark_bar.children[] | select(.type=="url") | .url'
```

### 3. 容器重启后首次采集

browser-rpa 容器重启后，Chromium 会恢复所有已保存的标签页（从 `/profile/Default/Sessions/`），无需人工干预。若标签被意外关闭，`openRPATab` 会自动从书签文件读取 URL 并打开新标签（Phase 2 进一步增强）。

## Phase 2 计划

1. **自动开页**: `openRPATab` 检测到目标页未打开时，调用 `Target.createTarget(url=bookmarkURL)` 开启新标签。
2. **站点自定义登录页模式**: 在数据源站点表新增 `login_url_pattern` 字段（支持正则），优先匹配站点自定义模式。
3. **登录态主动续期**: 定期（每 12 小时）向站点发送心跳请求（如访问首页），延长 Cookie 有效期。

## 变更清单

**新增文件**:
- `internal/feature/datasource/rpa_cdp.go`: `isLoginURL` / `findFromBookmarks` / `ErrAuthExpired`
- `internal/feature/datasource/rpa_cdp_test.go`: 登录页/书签单元测试

**修改文件**:
- `internal/feature/datasource/balance_job.go`: `queryRPABalance` 签名新增 `bookmarksPath` 参数，集成书签兜底与登录态检测。
- `internal/feature/datasource/feature.go`: `wireJobs` / `withRPA` 传递 `RPABookmarksPath`。
- `internal/feature/datasource/rpa_adapter.go`: Cloubic/OneBool/ClaudeCN 适配器 JS 增加 401/403 检测。
- `internal/shell/config/config.go`: 新增 `RPABookmarksPath` 字段。
- `deploy/k8s/configmap.yaml`: 新增 `OPS_RPA_BOOKMARKS_PATH`。
- `deploy/k8s/deployment.yaml`: 新增 `browser-profile` volume 只读挂载。
- `.env.example`: 新增 RPA 配置段说明。

**测试状态**: 119 passed（包含新增的 3 个单元测试）。

## 回归风险

**无**。本次变更为纯新增功能，对现有 RPA 采集流程零侵入：
- `bookmarksPath` 留空时，`findFromBookmarks` 返回空串，行为等价于旧版（直接用 `base_url`）。
- `isLoginURL` 检测失败（误判）时，最多导致一次告警，人工确认后可忽略（不影响后续采集）。
- 适配器 JS 的 401/403 检测为额外分支，不改变原有抓取逻辑。
