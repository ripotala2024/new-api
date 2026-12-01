# 分析站环境名称与版本号证据

项目本机证据：`.aib-runtime/evidence/debug-analytics-identity.ZRMPYW/`。独立浏览器进程和服务只绑定本机回环，请求夹具不含真实凭据。

| 检查 | 状态 | 实际结果 |
| --- | --- | --- |
| 原始提交的 Chrome 回放 | FAIL | `baseline.log`，退出 1；已输入版本但首屏不可见，标题仍为「镜像测试版」。 |
| 未提交补丁的 Chrome 回放 | PASS | `after.log`，桌面和窄屏的环境名、版本，以及缺省和演示分支检查均通过。 |
| 前端生产构建 | PASS | `after-build.log`，本地 `bun run build` 成功。 |
| 后端状态字段及构建版本 | PASS | 运行 `go test -count=1 ./internal/mirror -run '^TestStatusReportsBuildVersion$'`；`go run -ldflags '-X main.version=v0.1.2' ./cmd/analytics-site version` 输出 `analytics-site v0.1.2`。 |
| 实际部署 | NOT_RUN | 现场容器/路由身份未知，未访问或修改。 |

回放入口 `browser.cjs`，分别读取 `baseline-dist` 和 `after-dist`。用本地已装 Playwright，运行 `node <证据目录>/browser.cjs <证据目录> baseline` 或改用 `after`，截图分别为 `baseline-production-*.png` 和 `after-production-*.png`。
