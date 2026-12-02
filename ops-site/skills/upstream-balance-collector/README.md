# 上游余额采集专家 / upstream-balance-collector

版本：0.1.0（独立验证版）。来源基线：new-api main f26fca54cc3aa3eef1c3c53cf12c0207036eebd2。

本技能继承 ops-site 6 种协议及 11 个 RPA 适配器，不新增 MCP 或自建 Agent。宿主负责提供模型、浏览器及可信执行工具。第一阶段不改变生产轮询、数据库、告警及登录态。

## Octop 安装
1. 在专用 Octop 用户/专家的 Skill 管理界面导入本目录（若版本支持 ZIP 导入，ZIP 根目录为 upstream-balance-collector/，包含 SKILL.md 和其余文件；或按部署版本的 workspace skill 安装方式放置）。启用官方 octop-browser Skill/工具；不要共享运营账号和通用专家的 profile。
2. 设置受信任的站点 ID、账户引用、独立 profile、允许 origin、币种和预算；人工在该 profile 完成登录。不得把密码或 Token 写进技能。
3. 将确定性采集候选执行器部署在可信独立进程，由运维/未来调度器使用。它复用原有 Go provider 和 RPA adapter；**不是直接供模型调用的 shell 工具**。只在网络与浏览器权限隔离后接入专家。未配置该入口时，专家使用宿主只读浏览器，协议查询返回 tool_unavailable。禁止将有凭据的进程环境或文件系统挂载给 AI。
4. 先提交 schemas/request.schema.json 约定的任务，检查 JSON 与证据；首批只做对照测试，不写入生产余额。Octop 实际版本、安装 UI、权限工具、证据引用与调用网关需要部署方验证。

## 确定性执行入口（可选）
在仓库 ops-site/ 执行：
```sh
go build -o balance-skill-query ./cmd/balance-skill-query
go test ./internal/feature/datasource -run '^TestSkill'
go test ./cmd/balance-skill-query
```
输入为受信任的 operator config（stdin），协议密钥由执行进程环境 BALANCE_SKILL_TOKEN 注入，不能由模型传入。配置字段详见 cmd/balance-skill-query/main.go；仅输出脱敏候选 JSON。RPA 不使用该密钥，复用指定 CDP 及已知 adapter。所有候选都需独立确认；不把旧适配器的成功当成财务级验证。旧查询仍有缺失值、窗口、账户身份等限制，见 providers.md。

## 样例（非真实账户）
```json
{"version":"1","mode":"query","target_id":"test-station","account_ref":"operator-account-1","site_type":"rpa","adapter":"deepseek","base_url":"https://example.com/usage","allowed_origins":["https://example.com"],"profile":"test-station-1","expected_currency":"CNY","fields":["balance","today","month"],"timeout_seconds":120}
```

## 验收
- schemas 与 examples 中的契约；tests/check_contract.py 为离线覆盖、样例及安全约束检查（Python 3 标准库）。 
- Go 候选执行器的离线测试，以及既有 provider/RPA 回归测试。
- 真实环境必须独立验证登录态复用、账户隔离、不同币种和周期、失效/验证码、错误页面提示注入、网络出口控制及证据真实性。无真实环境验证不得自动入库或启用新配方。

官方能力参考：[Octop API](https://github.com/TencentCloud/Octop/blob/main/docs/api.md)、[Octop Browser Skill](https://github.com/TencentCloud/octop-browser/blob/main/skills/octop-browser/SKILL.md)。
