# 上游余额采集专家 / upstream-balance-collector

版本：0.3.0（独立运行、宿主无关候选版）。来源：ops-site 当前 6 种协议及 11 个 RPA 适配器。

## 运行方式

**已知站点由调度器直接调用 scripts/query.py，不启动 LLM。** 只有返回 failed、候选数据待复核或异常时，才按业务策略启动 Octop 专家；认证/验证码交人工。已有 Go 候选入口继续作为旧链路的兼容参考，本阶段不接入生产调度、数据库及告警。

- scripts/protocols.py：标准库 HTTP 执行器，包含 6 个成熟协议的独立解析分支；根据原 Go 实现迁移并修正缺失值、币种、口径歧义，目标环境不需要 Go 编译器。
- scripts/browser/*.js：从 Go 注册表原样生成的 11 个浏览器脚本，manifest.json 管理刷新策略；不手工维护两份 JS。
- scripts/browser_query.py：调用已安装的 octop-browser CLI 的固定脚本执行入口，复用独立 profile；不自研 MCP，不启动另一套 RPA 服务。初版要求人工预先打开准确余额页；非目标 origin/页面停止，禁止任意脚本。
- scripts/validate_result.py：离线语义预检；外部业务程序仍需验证证据来源、账户绑定与历史异常。

## 独立部署及快速查询

Python 3.11+；协议查询只用标准库，浏览器查询另外需要宿主已安装并验证兼容的 octop-browser CLI。解压 Skill ZIP 后可列出已支持的站点：

```sh
python3 scripts/query.py --list
python3 scripts/doctor.py --require-package
# 使用浏览器采集时额外检查已安装 CLI（不启动浏览器、不访问站点）：
python3 scripts/doctor.py --require-package --check-browser
```

可信调度器把 operator config 经 stdin 交给执行器。密钥仅由独立可信进程的 BALANCE_SKILL_TOKEN 环境变量注入，不进入模型、配置 JSON、命令行或日志。执行器及其工作目录、凭据、网络权限不能直接暴露给通用专家的 Bash；管理员必须先设置站点、账号、只读权限、独立 profile 和出口限制。

示例 operator config（非真实站点）：

```json
{"target_id":"test-station","account_ref":"test-account","site_type":"sub2api","base_url":"https://example.com","allowed_origins":["https://example.com"],"expected_currency":"USD","account_binding_verified":false,"timeout_seconds":30}
```

```sh
# 由可信 Secret 管理器向执行进程注入 BALANCE_SKILL_TOKEN。
# evidence 目录须预先创建，限制访问权限。
python3 scripts/query.py --evidence-dir /path/to/private/evidence < operator-config.json
```

new-api 另需 user_id；kiro 的币种是 CREDIT；kimi 使用固定官方 API origin。浏览器站点 site_type=rpa、adapter 为 manifest 中的名字、profile 为预先绑定的独立 Octop profile；不能设置协议 Token。base_url 是该 profile 已打开的准确余额页，允许 SPA fragment，不允许查询参数。含固定跨域 API 的适配器（Cloubic、Krill、BigModel）须将对应 API origin 加入 allowed_origins；同一 profile 必须串行运行，防止重载或标签切换互相干扰。

退出码：0=success（协议字段明确、可信运营侧已核验绑定且成功保存脱敏证据）；3=candidate（待核验，不能自动入库）；4=failed/human_required（JSON 内区分错误）；2=配置/执行错误。不要用退出码代替业务字段检查。HTTP 超时与浏览器执行预算已设，调用方还必须设置总任务硬超时。HTTP 禁止重定向；浏览器跨域网络访问仍需宿主出口规则。旧 RPA 脚本仅返回候选金额，若指定私有 evidence-dir，会保存带脚本 SHA256 的候选收据（包括未确认的零值观察）。其他消费观察值以 receipt 证据保留，未核实的窗口不写入消费字段。当前并非所有 RPA 都可无 AI 确认；后续需对每站补齐原始证据及账户绑定后逐站启用自动通过。

## Claude Code / Codex / Octop 等宿主接入

同一个 Skill ZIP 可作为通用 Agent Skills 目录安装；不另起 Agent 或 MCP 服务。安装路径、可信工具边界、结果路由及浏览器替换接口见 [references/agent-hosts.md](references/agent-hosts.md)。`scripts/route_result.py` 对脱敏请求和结果做离线预检与调度建议，永远不授权写库。可信 Python 宿主可向 `query.run(..., browser_backend=...)` 注入受控 BrowserBackend；命令行默认仍使用 Octop。

## Octop 专家安装

在专用 Octop 用户/专家的技能管理界面导入本 ZIP（实际安装入口以部署版本为准），启用官方 octop-browser 工具。专家接收 schema 定义的业务请求及可信执行器脱敏输出；已知站点的正常轮询由调度方直接调用脚本，无需先启动专家。AI 不接触 operator config、Token、受信任脚本修改权或通用任意 JS。登录过期等转人工。实际 Octop 实例的工具权限、profile 访问及专家网关调用需要现场验证。

## 源码同步、测试及打包

以下命令在仓库 ops-site/ 下执行。修改 Go RPA 注册表后重新生成 JS；打包前检查生成产物必须完全一致：

```sh
S=skills/upstream-balance-collector
python3 "$S/scripts/export_adapters.py" --source internal/feature/datasource/rpa_adapter.go
python3 "$S/scripts/export_adapters.py" --source internal/feature/datasource/rpa_adapter.go --check
python3 "$S/tests/check_contract.py"
python3 "$S/tests/test_script_runner.py"
python3 "$S/tests/test_agent_contract.py"
python3 "$S/tests/test_installed_skill.py"
# 或直接执行全量离线测试 + 可复现 ZIP + 解包自检：
python3 "$S/scripts/release.py" --output /tmp/upstream-balance-collector-0.3.0.zip
```

ZIP 包含 SKILL.md、references、schemas、Python 执行器、doctor.py、PACKAGE.json 文件哈希清单及全部 JS，不包含账号、配置、日志、缓存、编译产物或测试数据。协议 Python 分支目前与生产 Go 实现并存（部署独立性优先），必须保持协议回归测试及口径同步；后续评估统一共享实现。真实登录态、余额证据、口径与 Octop 兼容性未验收前，禁止切换生产采集。

官方参考：[Octop Browser](https://github.com/TencentCloud/octop-browser)、[官方 Skill](https://github.com/TencentCloud/octop-browser/blob/main/skills/octop-browser/SKILL.md)。
