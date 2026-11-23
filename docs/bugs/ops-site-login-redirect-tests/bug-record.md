---
bugRef: BUG-OPS-SITE-LOGIN-REDIRECT-TESTS
contractVersion: dev-debug/v1
statusAuthority: Plane / Agent-OS
category: ci
severity: medium
sourceCommit: 8c1a3cecb5428255580ab7f4cc882b0ce2462d1e
createdAt: 2026-11-23T13:28:58Z
status: PASS
---

# ops-site 登录重定向测试预期过时

1. **现象与环境**：本地 `main`，Go 1.25.1（darwin/arm64），保留[代理路由修复](../ops-site-proxy-head-conflict/bug-record.md)。该修复通过后，全量测试还剩 4 个鉴权跳转断言失败。仅记录本地证据，未读取或更新正式工单。
2. **复现**：全量测试退出 1；单独运行 `TestRequire_RedirectsWithoutCookie` 也在 `Location` 断言失败。[证据索引](diagnosis-evidence.md)
3. **最小复现**：向 `auth.Require` 包裹的处理器发送无 Cookie 的 `GET /f/channel/`。旧断言期望 302 `/login`，实际为 302 `/login?expired=1&return=%2Ff%2Fchannel%2F`；每次使用新请求和记录器。
4. **假设**：H-01 精确字符串预期过时，应能找到有意引入回跳的提交；H-02 缺 Cookie 被意外当作过期，原提交应只变更失效 Cookie 分支；H-03 代理修复或外壳引入变化，直接调用 `auth.Require` 应不复现。
5. **探针**：`0fab70da6` 为缺失、无效 Cookie 两条分支一同加入 `loginRedirect`，同时增加登录表单回跳处理。单独的 `auth.Require` 测试仍失败，且上轮用修复前源码复现了同一组失败。H-01 成立，H-02、H-03 不成立。
6. **根因**：会话续期增加了登录后的回跳，四个测试仍精确匹配旧的裸 `/login`。
7. **修复**：只改测试。解析 `Location` 并校验 302、站内 `/login`、`expired=1` 和原请求 URI；单元测试还覆盖原查询参数。未更改鉴权实现，未提交。
8. **验证**：4 个定向用例、ops-site 全量测试（36 个包通过）、模块构建均为 `PASS`。
9. **剩余风险**：浏览器、生产和 CI 为 `NOT_RUN`，证据只覆盖当前本地补丁。

<!-- AIB_BUG_RECORD_START -->
```json
{
  "bugRef":"BUG-OPS-SITE-LOGIN-REDIRECT-TESTS",
  "contractVersion":"dev-debug/v1",
  "statusAuthority":"Plane / Agent-OS",
  "category":"ci",
  "severity":"medium",
  "sourceCommit":"8c1a3cecb5428255580ab7f4cc882b0ce2462d1e",
  "createdAt":"2026-11-23T13:28:58Z",
  "status":"PASS",
  "symptom":"4 个未登录跳转测试因 Location 旧预期而失败。",
  "environment":{"branch":"main","go":"1.25.1","platform":"darwin/arm64","priorProxyPatchSha256":"ea88574b5aea694a4be9776f73ba9878d459f65ccdc59688689d178f8b6cda57","testPatchSha256":"dfbd9097c57641d92143a31e9e29d8b472280bc3c20c9067f9319a972bb76603"},
  "minimalRepro":"修复前运行 go test -mod=readonly -count=1 -run '^TestRequire_RedirectsWithoutCookie$' ./internal/shell/auth；无 Cookie 的 GET 返回带 expired 和 return 的 302，旧断言要求裸 /login。",
  "hypotheses":[{"id":"H-01","prediction":"应有提交有意增加回跳参数且登录表单消费它。"},{"id":"H-02","prediction":"若缺失 Cookie 不应回跳，原提交只会改动已存在但无效的 Cookie 分支。"},{"id":"H-03","prediction":"若因外壳或代理补丁，单独的 auth.Require 测试不会产生相同的 Location。"}],
  "probes":[{"hypothesis":"H-01","evidenceRef":"EVID-003","observation":"0fab70da6 同时修改重定向和登录表单回跳，确认属于预期行为。"},{"hypothesis":"H-02","evidenceRef":"EVID-003","observation":"同一提交明确在缺失和无效 Cookie 两条分支使用回跳。"},{"hypothesis":"H-03","evidenceRef":"EVID-002","observation":"绕过功能路由和代理，auth.Require 仍重现相同参数。"}],
  "rootCause":"会话续期引入登录后回跳，但四个测试仍将 Location 与旧的裸 /login 精确比较。",
  "fixCommit":null,
  "reproductionEvidence":[
    {"evidenceId":"EVID-001","kind":"test","commandOrUrl":"cd ops-site && go test -mod=readonly -count=1 ./...","status":"FAIL","exitCode":1,"reason":"四个测试的 Location 旧预期与实际不符。","observedAt":"2026-11-23T13:29:07.518Z","sourceRevision":"8c1a3cecb5428255580ab7f4cc882b0ce2462d1e","artifacts":[".aib-runtime/evidence/debug-ops-site-login-redirect-20261123T132858Z-54589/artifacts/module-red.log"]},
    {"evidenceId":"EVID-002","kind":"test","commandOrUrl":"cd ops-site && go test -mod=readonly -count=1 -run '^TestRequire_RedirectsWithoutCookie$' ./internal/shell/auth","status":"FAIL","exitCode":1,"reason":"单独的鉴权中间件返回 302 和回跳参数，旧测试预期裸 /login。","observedAt":"2026-11-23T13:29:08.397Z","sourceRevision":"8c1a3cecb5428255580ab7f4cc882b0ce2462d1e","artifacts":[".aib-runtime/evidence/debug-ops-site-login-redirect-20261123T132858Z-54589/artifacts/auth-red.log"]},
    {"evidenceId":"EVID-003","kind":"command","commandOrUrl":"git show --format='%h %s' 0fab70da6 -- ops-site/internal/shell/auth/middleware.go","status":"PASS","exitCode":0,"observation":"会话续期提交有意为缺失与无效 Cookie 同时保存回跳，并在登录处理器中使用。","observedAt":"2026-11-23T13:29:23.574Z","sourceRevision":"8c1a3cecb5428255580ab7f4cc882b0ce2462d1e","artifacts":[".aib-runtime/evidence/debug-ops-site-login-redirect-20261123T132858Z-54589/artifacts/redirect-contract.log"]}
  ],
  "regressionEvidence":[
    {"evidenceId":"EVID-004","kind":"test","commandOrUrl":"cd ops-site && go test -mod=readonly -count=1 -v -run '^(TestRequire_RedirectsWithoutCookie|TestMobileHomeStillGuardedByAuth|TestStationsEndpointRequiresAuth|TestServer_UnauthedFeatureRedirects)$' ./internal/shell/auth ./internal/shell/server","status":"PASS","exitCode":0,"observedAt":"2026-11-23T13:30:59.520Z","sourceRevision":"8c1a3cecb5428255580ab7f4cc882b0ce2462d1e","artifacts":[".aib-runtime/evidence/debug-ops-site-login-redirect-20261123T132858Z-54589/artifacts/redirect-green.log"]},
    {"evidenceId":"EVID-005","kind":"test","commandOrUrl":"cd ops-site && go test -mod=readonly -count=1 ./...","status":"PASS","exitCode":0,"observedAt":"2026-11-23T13:31:07.274Z","sourceRevision":"8c1a3cecb5428255580ab7f4cc882b0ce2462d1e","artifacts":[".aib-runtime/evidence/debug-ops-site-login-redirect-20261123T132858Z-54589/artifacts/module-green.log"]},
    {"evidenceId":"EVID-006","kind":"build","commandOrUrl":"cd ops-site && go build -mod=readonly ./...","status":"PASS","exitCode":0,"observedAt":"2026-11-23T13:31:07.554Z","sourceRevision":"8c1a3cecb5428255580ab7f4cc882b0ce2462d1e","artifacts":[".aib-runtime/evidence/debug-ops-site-login-redirect-20261123T132858Z-54589/artifacts/module-build.log"]}
  ],
  "remainingRisk":["无修复提交，验证针对基线加未提交补丁；未运行浏览器、生产或 CI。"]
}
```
<!-- AIB_BUG_RECORD_END -->
