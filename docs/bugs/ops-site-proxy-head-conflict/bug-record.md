---
bugRef: BUG-OPS-SITE-PROXY-HEAD-CONFLICT
contractVersion: dev-debug/v1
statusAuthority: Plane / Agent-OS
category: defect
severity: high
sourceCommit: 8c1a3cecb5428255580ab7f4cc882b0ce2462d1e
createdAt: 2026-11-23T13:17:00Z
status: FAIL
---

# ops-site 关联站点路由注册冲突

1. **现象与环境**：本地 `main`，Go 1.25.1（darwin/arm64）。数据源存储可用时，`ServeMux` 在挂载关联站点代理路由时 panic。此编号仅用于本地证据；未读取或更新 Plane / Agent-OS 记录。
2. **复现证据**：原始启动与数据源测试退出 1；新增回归测试在改生产代码前以相同 panic 退出 1。命令与日志见[证据索引](diagnosis-evidence.md)。
3. **最小复现**：用空业务逻辑的 handler 向新的 `ServeMux` 注册 `GET /proxy/{id}/__ops/auth-status` 与 `HEAD /proxy/{id}/{path...}`，期望可分流，实际在第二次注册时 panic。每次运行使用新的 mux，不连接外部站点。
4. **假设**：H-01 方法与路径的优先级不可比较，改通配方法为 `GET` 后应可注册且仍接收 `HEAD`；H-02 外壳重复拼接前缀，绕过外壳应不再冲突；H-03 站点库或上游 handler 执行导致 panic，不调用业务应不复现。
5. **探针**：最小程序仍在注册时 panic，排除 H-02、H-03。只将通配方法改为 `GET` 后，普通 `HEAD` 请求返回通配 handler 的 200，登录状态 `HEAD` 请求返回专用 handler 的 204，支持 H-01。
6. **根因**：Go 的 `GET` 模式同时匹配 `HEAD`。通配 `HEAD` 的方法范围更窄、路径范围更宽，和专用 `GET` 无法建立优先级。
7. **修复**：移除通配代理的显式 `HEAD` 注册。在真实的关联站点路由挂载函数上验证转发和分流；不变更权限或上游逻辑。修复只在本地工作树，未提交。
8. **验证**：新增回归用例、原始受影响包测试、模块构建均为 `PASS`。模块全量测试为 `FAIL`：4 个登录跳转测试断言 `/login`，实际为带 `expired` 和 `return` 参数的 302；使用修复前源码的对照测试复现了全部 4 个失败。
9. **剩余风险**：现有登录跳转断言与行为不一致，独立于本次路由修复。浏览器、生产与 CI 验证为 `NOT_RUN`，本次只验证本地 Go 模块。

<!-- AIB_BUG_RECORD_START -->
```json
{
  "bugRef": "BUG-OPS-SITE-PROXY-HEAD-CONFLICT",
  "contractVersion": "dev-debug/v1",
  "statusAuthority": "Plane / Agent-OS",
  "category": "defect",
  "severity": "high",
  "sourceCommit": "8c1a3cecb5428255580ab7f4cc882b0ce2462d1e",
  "createdAt": "2026-11-23T13:17:00Z",
  "status": "FAIL",
  "symptom": "挂载关联站点代理时 Go ServeMux panic，阻止 ops-site 初始化。",
  "environment": {"branch": "main", "go": "1.25.1", "platform": "darwin/arm64", "worktreePatchSha256": "ea88574b5aea694a4be9776f73ba9878d459f65ccdc59688689d178f8b6cda57"},
  "minimalRepro": "在新 ServeMux 上注册 GET /proxy/{id}/__ops/auth-status，再注册 HEAD /proxy/{id}/{path...}。第二次注册在未处理任何请求时 panic。",
  "hypotheses": [
    {"id": "H-01", "prediction": "通配方法从 HEAD 改为 GET 后，注册可完成，且两种 HEAD 请求分别命中通配和专用处理器。"},
    {"id": "H-02", "prediction": "若是外壳拼接前缀错误，绕过该外壳的直接注册不会 panic。"},
    {"id": "H-03", "prediction": "若是存储或上游逻辑导致，使用空业务逻辑的 handler 且未请求时不会 panic。"}
  ],
  "probes": [
    {"hypothesis": "H-01", "evidenceRef": "EVID-002", "observation": "只改通配方法后注册成功，HEAD 探针返回 200 和 204。"},
    {"hypothesis": "H-02", "evidenceRef": "EVID-002", "observation": "未使用外壳和功能前缀的两个模式仍然冲突。"},
    {"hypothesis": "H-03", "evidenceRef": "EVID-002", "observation": "未访问数据库、未调用上游、未执行 handler 即 panic。"}
  ],
  "rootCause": "GET 模式覆盖 HEAD；显式通配 HEAD 的方法更具体但路径更宽，与专用的 GET 登录状态模式冲突。",
  "fixCommit": null,
  "reproductionEvidence": [
    {
      "evidenceId": "EVID-001", "kind": "test",
      "commandOrUrl": "cd ops-site && go test -mod=readonly ./cmd/ops-site ./internal/feature/datasource ./internal/feature/errmon ./internal/feature/latmon ./internal/shell/datasourcestore ./internal/shell/station",
      "status": "FAIL", "exitCode": 1, "reason": "启动与代理测试在注册 ServeMux 路由时 panic。",
      "observedAt": "2026-11-23T13:17:06.048Z", "sourceRevision": "8c1a3cecb5428255580ab7f4cc882b0ce2462d1e",
      "artifacts": [".aib-runtime/evidence/debug-ops-site-proxy-head-20261123T131659Z-48037/artifacts/original-red.log"]
    },
    {
      "evidenceId": "EVID-002", "kind": "test",
      "commandOrUrl": "cd ops-site && go run \"$art/servemux_probe.go\"",
      "status": "PASS", "exitCode": 0, "observation": "原模式触发预期 panic；只替换通配方法后，两个 HEAD 请求分别得到 200 和 204。",
      "observedAt": "2026-11-23T13:17:07.277Z", "sourceRevision": "8c1a3cecb5428255580ab7f4cc882b0ce2462d1e",
      "artifacts": [".aib-runtime/evidence/debug-ops-site-proxy-head-20261123T131659Z-48037/artifacts/minimal-probe.log"]
    },
    {
      "evidenceId": "EVID-003", "kind": "test",
      "commandOrUrl": "cd ops-site && go test -mod=readonly -count=1 -run '^TestProxy_HeadAndAuthStatusRoutes$' ./internal/feature/datasource",
      "status": "FAIL", "exitCode": 1, "reason": "只加入回归测试、未改生产代码，仍因通配 HEAD 与专用 GET 冲突而 panic。",
      "observedAt": "2026-11-23T13:17:51.582Z", "sourceRevision": "8c1a3cecb5428255580ab7f4cc882b0ce2462d1e",
      "artifacts": [".aib-runtime/evidence/debug-ops-site-proxy-head-20261123T131659Z-48037/artifacts/regression-red.log"]
    }
  ],
  "regressionEvidence": [
    {
      "evidenceId": "EVID-004", "kind": "test",
      "commandOrUrl": "cd ops-site && go test -mod=readonly -count=1 -v -run '^TestProxy_HeadAndAuthStatusRoutes$' ./internal/feature/datasource",
      "status": "PASS", "exitCode": 0, "observation": "未提交补丁上，3 个分流用例通过。",
      "observedAt": "2026-11-23T13:19:03.347Z", "sourceRevision": "8c1a3cecb5428255580ab7f4cc882b0ce2462d1e",
      "artifacts": [".aib-runtime/evidence/debug-ops-site-proxy-head-20261123T131659Z-48037/artifacts/regression-green.log"]
    },
    {
      "evidenceId": "EVID-005", "kind": "test",
      "commandOrUrl": "cd ops-site && go test -mod=readonly ./cmd/ops-site ./internal/feature/datasource ./internal/feature/errmon ./internal/feature/latmon ./internal/shell/datasourcestore ./internal/shell/station",
      "status": "PASS", "exitCode": 0, "observation": "未提交补丁上，原先失败的启动与数据源测试通过。",
      "observedAt": "2026-11-23T13:19:08.110Z", "sourceRevision": "8c1a3cecb5428255580ab7f4cc882b0ce2462d1e",
      "artifacts": [".aib-runtime/evidence/debug-ops-site-proxy-head-20261123T131659Z-48037/artifacts/original-after.log"]
    },
    {
      "evidenceId": "EVID-006", "kind": "test",
      "commandOrUrl": "cd ops-site && go test -mod=readonly -count=1 ./...",
      "status": "FAIL", "exitCode": 1, "reason": "4 个未登录跳转测试仍预期不带查询参数的 /login，基线同样失败。",
      "observedAt": "2026-11-23T13:20:20.619Z", "sourceRevision": "8c1a3cecb5428255580ab7f4cc882b0ce2462d1e",
      "artifacts": [".aib-runtime/evidence/debug-ops-site-proxy-head-20261123T131659Z-48037/artifacts/module-test.log", ".aib-runtime/evidence/debug-ops-site-proxy-head-20261123T131659Z-48037/artifacts/auth-baseline.log"]
    },
    {
      "evidenceId": "EVID-007", "kind": "build",
      "commandOrUrl": "cd ops-site && go build -mod=readonly ./...",
      "status": "PASS", "exitCode": 0, "observation": "未提交补丁上，ops-site 模块构建通过。",
      "observedAt": "2026-11-23T13:20:20.699Z", "sourceRevision": "8c1a3cecb5428255580ab7f4cc882b0ce2462d1e",
      "artifacts": [".aib-runtime/evidence/debug-ops-site-proxy-head-20261123T131659Z-48037/artifacts/module-build.log"]
    }
  ],
  "remainingRisk": ["认证跳转的 4 个基线失败未修复。", "未产生修复提交；PASS 仅适用于本地补丁和对应测试，非发布凭据。", "浏览器、生产和 CI 均未运行。"]
}
```
<!-- AIB_BUG_RECORD_END -->
