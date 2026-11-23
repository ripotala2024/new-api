# 关联站点代理路由诊断证据

适用基线为 `8c1a3cecb5428255580ab7f4cc882b0ce2462d1e`，Go 1.25.1（darwin/arm64）。修复后的结果针对基线加未提交 Go 补丁，补丁 SHA-256 见[缺陷记录](bug-record.md)。原始输出保存在当前工作区的忽略目录：`art="$(git rev-parse --show-toplevel)/.aib-runtime/evidence/debug-ops-site-proxy-head-20261123T131659Z-48037/artifacts"`。以下命令从 `ops-site/` 运行。

| 证据 | 类型 | UTC 观测时间 | 状态 | 预期 → 观测 | 本地日志 |
| --- | --- | --- | --- | --- | --- |
| EVID-001 | test | 2026-11-23 13:17:06 | FAIL（退出 1） | 启动及代理测试通过 → 注册路由 panic | `original-red.log` |
| EVID-002 | test | 2026-11-23 13:17:07 | PASS | 两路由可独立复现；仅切换通配方法可解冲突 → 原模式 panic，通配改用 `GET` 后两个 `HEAD` 请求分别得 200 和 204 | `minimal-probe.log` |
| EVID-003 | test | 2026-11-23 13:17:51 | FAIL（退出 1） | 修复前回归应红 → 同一注册 panic | `regression-red.log` |
| EVID-004 | test | 2026-11-23 13:19:03 | PASS | 资源 `HEAD` 转发，登录状态 `GET` / `HEAD` 本地处理 → 3 个用例通过 | `regression-green.log` |
| EVID-005 | test | 2026-11-23 13:19:08 | PASS | 原始测试重新运行应通过 → 6 个包通过 | `original-after.log` |
| EVID-006 | test | 2026-11-23 13:20:20 | FAIL（退出 1） | 模块全量应通过 → 有 4 个登录跳转测试失败 | `module-test.log` |
| EVID-007 | build | 2026-11-23 13:20:20 | PASS | 编译成功 → 退出 0 | `module-build.log` |
| EVID-008 | test | 2026-11-23 13:20:58 | FAIL（退出 1） | 基线对照 → 同样 4 个登录跳转测试失败 | `auth-baseline.log` |

## 重放命令

```bash
# EVID-001、EVID-005：分别在原始源码和修复后的工作树运行
go test -mod=readonly ./cmd/ops-site ./internal/feature/datasource ./internal/feature/errmon ./internal/feature/latmon ./internal/shell/datasourcestore ./internal/shell/station

# EVID-002：每个变体新建 ServeMux；不连接外部站点
go run "$art/servemux_probe.go"

# EVID-003、EVID-004：前者仅加测试，后者加正式修复
go test -mod=readonly -count=1 -run '^TestProxy_HeadAndAuthStatusRoutes$' ./internal/feature/datasource
go test -mod=readonly -count=1 -v -run '^TestProxy_HeadAndAuthStatusRoutes$' ./internal/feature/datasource

# EVID-006、EVID-007：在修复后的工作树运行
go test -mod=readonly -count=1 ./...
go build -mod=readonly ./...

# EVID-008：overlay 仅用基线替换两份修改过的 Go 源文件，不切换分支
go test -mod=readonly -count=1 -overlay "$art/baseline-overlay.json" -run '^(TestRequire_RedirectsWithoutCookie|TestMobileHomeStillGuardedByAuth|TestStationsEndpointRequiresAuth|TestServer_UnauthedFeatureRedirects)$' ./internal/shell/auth ./internal/shell/server
```

产品代码未加入调试日志。重放程序、基线文件和原始日志留在忽略目录，不是已交付的团队附件。没有运行浏览器、生产实例或 CI。