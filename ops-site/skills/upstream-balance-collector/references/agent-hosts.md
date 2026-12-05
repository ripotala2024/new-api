# 跨 Agent 宿主接入（v0.3.0）

## 安装与信任边界

将发布 ZIP 解压为完整的 upstream-balance-collector 目录。Claude Code 项目级放在 .claude/skills/，用户级 ~/.claude/skills/；Codex 项目级放在 .agents/skills/，用户级 ~/.agents/skills/；Octop 使用部署版本提供的 Skill 导入入口。安装后新开会话，检查宿主是否发现 SKILL.md。参考：[OpenAI CLI 官方安装说明](https://developers.openai.com/api/reference/cli)；实际宿主版本和权限仍需验收。

安装只提供技能知识，不自动提供余额访问权限。部署时将同一发布包的可信执行器副本放在独立、只读目录，由独立服务账号或受限进程运行；禁止 Agent 的通用 Bash 读取该进程的环境、凭据、operator config、证据目录或浏览器会话，也不得修改可信脚本。Agent 只能调用已经批准的业务工具（可复用宿主已有工具/网关），不要求新增 MCP 服务。没有安全工具即返回 tool_unavailable。仅复制目录不是可投产的安全隔离。

## 宿主调用契约

- 用户或调度器选择授权站点与账号；宿主检查调用者权限、将业务引用映射到固定运营配置。模型不得传入 Token、Cookie、user_id、任意 URL、profile、account_binding_verified、命令或证据路径。
- 可信执行器调用 scripts/query.py，独立管理凭据、网络出口、硬超时与账户绑定，返回脱敏 result JSON。业务 request.schema.json 是专家任务契约，与 query.py 的 operator config 不相同，禁止直接把模型 request 转为运营配置。
- 宿主在可信边界校验 request/result 的 JSON Schema，随后可执行下述离线路由；最终证据真实性、账户绑定、历史异常及写库权限仍由业务程序判断。仅将必需的脱敏字段交给专家。
- 正常已验证结果不启动 AI。需要复核先尝试确定性证据校验，仍不明确再调用 Verify；Diagnose 只用于受限故障诊断；Learn 只能由授权运营明确发起，候选配方必须审批。
- 遇登录过期、验证码、MFA 或账户不符交人工；forbidden 停止；网络/限流/超时由宿主按有界重试策略处理；工具缺失及内部错误交运营，不自动请求模型绕过。

## 离线路由工具

    python3 scripts/route_result.py request.json result.json

输出 action/reason/expert_mode/missing_fields，永远附 trusted_evidence_verified=false 与 write_authorized=false。action=review 表示返回运营系统审核（包括正常成功）；verify 表示确定性核验优先、必要时调用专家；diagnose 表示受限诊断；retry、human、stop 按上述边界处理。--anomaly 由可信业务方根据历史阈值显式设置，--require-all-fields 仅在必需消费字段缺失时启用；默认不因可选消费字段缺失反复启动 AI。无有效契约返回 stop/invalid_contract 和退出码 2。此工具不做完整 JSON Schema 或证据认证、不访问上游、不写库。

## 浏览器后端

命令行继续使用 Octop CLI。可信 Python 宿主可通过 query.run(c, token, evidence_dir, browser_backend=backend) 注入实现 browser_query.BrowserBackend 的对象；不能通过模型参数或 operator JSON 动态加载任意实现。详见 browser.md。其他浏览器产品尚未提供已验收的具体实现。

## 验收顺序

1. 在可信运行目录执行 doctor.py --require-package 和 query.py --list。
2. 不带生产凭据跑全量离线发布测试，确认包 SHA256。
3. 对各宿主确认技能发现、工具授权与拒绝未绑定账户，验证脱敏结果。
4. 协议真实只读账户及 Octop/替代浏览器逐站验收，通过才允许生产切换；本版本不改变 OPS Site 调度、数据库或告警。
