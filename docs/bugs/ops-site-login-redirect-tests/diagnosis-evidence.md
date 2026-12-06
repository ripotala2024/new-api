# 登录回跳测试诊断证据

本地基线 `8c1a3cecb5428255580ab7f4cc882b0ce2462d1e`，Go 1.25.1（darwin/arm64）。下表各项均保留原有代理路由补丁；验证项另外包含未提交的认证测试补丁，摘要见[缺陷记录](bug-record.md)。原始日志位于当前工作区 `.aib-runtime/evidence/debug-ops-site-login-redirect-20261123T132858Z-54589/artifacts/`，未对外发布。

| 证据 | 类型 | UTC 观测时间 | 状态 | 预期 → 观测 | 日志 |
| --- | --- | --- | --- | --- | --- |
| EVID-001 | test | 13:29:07 | FAIL（退出 1） | 全量通过 → 四个跳转断言失败 | `module-red.log` |
| EVID-002 | test | 13:29:08 | FAIL（退出 1） | 单独认证测试通过 → 仍期待旧的裸 `/login` | `auth-red.log` |
| EVID-003 | command | 13:29:23 | PASS | 检查契约来源 → `0fab70da6` 同时更新缺失及无效 Cookie 的回跳分支 | `redirect-contract.log` |
| EVID-004 | test | 13:30:59 | PASS | 四个定向用例通过 → 4/4 通过 | `redirect-green.log` |
| EVID-005 | test | 13:31:07 | PASS | 全量通过 → 36 个包通过 | `module-green.log` |
| EVID-006 | build | 13:31:07 | PASS | 模块编译成功 → 退出 0 | `module-build.log` |

重放（2026-11-23）。测试从 `ops-site/` 运行，默认使用测试自身创建的请求、测试服务器和夹具，无需线上数据。

```bash
# EVID-001、EVID-005：分别在更新断言的前后运行
go test -mod=readonly -count=1 ./...
# EVID-002：更新前，在认证中间件这一最小边界复现
go test -mod=readonly -count=1 -run '^TestRequire_RedirectsWithoutCookie$' ./internal/shell/auth
# EVID-004、EVID-006：在更新断言后运行
go test -mod=readonly -count=1 -v -run '^(TestRequire_RedirectsWithoutCookie|TestMobileHomeStillGuardedByAuth|TestStationsEndpointRequiresAuth|TestServer_UnauthedFeatureRedirects)$' ./internal/shell/auth ./internal/shell/server
go build -mod=readonly ./...
```

EVID-003 从仓库根运行 `git show --format='%h %s' 0fab70da6 -- ops-site/internal/shell/auth/middleware.go`。无临时日志写入产品代码。浏览器、生产与 CI 未运行。
